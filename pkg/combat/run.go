package combat

import (
	"context"
	"fmt"
	"image"
	"sync"
	"time"
)

// IO is what a fight needs from the game.
type IO interface {
	Capture(ctx context.Context) (image.Image, error)
	Move(ctx context.Context, dx, dy int) error
	Key(ctx context.Context, key string, down bool) error
}

// Foregrounder is an IO that can tell whether the game takes input now.
type Foregrounder interface {
	Foreground() bool
}

// RunOptions configure a fight.
type RunOptions struct {
	// Check reads a frame's slower signs (the recipe's nodes), at most once
	// every CheckEveryMS (default 300), after the fighter saw that frame:
	// its result counts from the next frame on; nil reads none.
	Check        func(ctx context.Context, img image.Image) (Checks, error)
	CheckEveryMS int
	// Exit reads on every frame whether the fight is over for the recipe
	// (a dialogue, a death's choices), before the fighter sees the frame:
	// keys are pressed only on recent frames (Fighter.Tick), so a click
	// does not land on a dialogue that opened between two checks. It sets
	// Checks.Exit; nil leaves it to Check.
	Exit func(ctx context.Context, img image.Image) (bool, error)
	// Tick is the control period (default 10 ms).
	Tick time.Duration
	// Serial makes capture and input take turns (one connection).
	Serial bool
	// Stop reports an operator's stop, checked every tick; the fight ends
	// without an error.
	Stop func() bool
	// OnFrame and OnTick observe the fight, for its log.
	OnFrame func(img image.Image, f Features, c Checks, at time.Time)
	OnTick  func(now time.Time, d Decision)
}

// Result summarizes a fight.
type Result struct {
	Frames  int            `json:"frames"`
	Presses map[string]int `json:"presses"`
	Seconds float64        `json:"seconds"`
	Last    Status         `json:"last"`
}

// Run fights until the fighter is done, the context ends or the game
// fails. The keys are released however it ends.
func Run(ctx context.Context, f *Fighter, io IO, o RunOptions) (Result, error) {
	if o.Tick <= 0 {
		o.Tick = 10 * time.Millisecond
	}
	if o.CheckEveryMS <= 0 {
		o.CheckEveryMS = 300
	}
	start := time.Now()
	r := &runner{f: f, io: io, o: o, down: map[string]time.Time{}, res: Result{Presses: map[string]int{}}}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errc := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := r.perceive(ctx); err != nil && ctx.Err() == nil {
			errc <- err
		}
	}()
	err := r.control(ctx, errc)
	cancel()
	wg.Wait()
	r.releaseAll(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.res.Seconds = time.Since(start).Seconds()
	return r.res, err
}

type runner struct {
	f  *Fighter
	io IO
	o  RunOptions

	fmu sync.Mutex // the fighter
	dmu sync.Mutex // the driver, when serial
	// down are the keys held, or maybe held (a press that failed half-way),
	// and when to let go (zero: until told); control loop only, and
	// releaseAll after it
	down map[string]time.Time

	mu  sync.Mutex
	res Result
}

func (r *runner) device(fn func() error) error {
	if r.o.Serial {
		r.dmu.Lock()
		defer r.dmu.Unlock()
	}
	return fn()
}

func (r *runner) perceive(ctx context.Context) error {
	var lastCheck time.Time
	var checks Checks
	for ctx.Err() == nil {
		var img image.Image
		if err := r.device(func() error {
			var err error
			img, err = r.io.Capture(ctx)
			return err
		}); err != nil {
			return err
		}
		at := time.Now()
		if r.o.Check != nil && lastCheck.IsZero() {
			// the first frame is checked before the fighter acts on any
			// (a chest selected is never struck), then dropped: the check
			// made it old
			c, err := r.o.Check(ctx, img)
			if err != nil {
				return err
			}
			checks, lastCheck = c, at
			continue
		}
		ft := r.f.s.Measure(img)
		if r.o.Exit != nil {
			exit, err := r.o.Exit(ctx, img)
			if err != nil {
				return err
			}
			checks.Exit = exit
		}
		r.fmu.Lock()
		r.f.OnFrame(ft, checks, at)
		r.fmu.Unlock()
		r.mu.Lock()
		r.res.Frames++
		r.mu.Unlock()
		if r.o.OnFrame != nil {
			r.o.OnFrame(img, ft, checks, at)
		}
		// the slower checks after the fighter has the frame, for the
		// frames that follow: a recipe's check updates its whole state and
		// takes a second and more live, and the frame it delayed was too
		// old to press a key on or to aim by (live, 2026-11-14: one fight
		// stood still for 50 s, the others struck at old bearings)
		if r.o.Check != nil && time.Since(lastCheck) >= ms(r.o.CheckEveryMS) {
			c, err := r.o.Check(ctx, img)
			if err != nil {
				return err
			}
			checks, lastCheck = c, at
		}
	}
	return ctx.Err()
}

func (r *runner) control(ctx context.Context, errc <-chan error) error {
	tick := time.NewTicker(r.o.Tick)
	defer tick.Stop()
	fg, _ := r.io.(Foregrounder)
	for {
		var now time.Time
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-errc:
			return err
		case <-tick.C:
			now = time.Now()
		}
		if err := r.letGo(ctx, now); err != nil {
			return err
		}
		if r.o.Stop != nil && r.o.Stop() {
			return nil
		}
		if fg != nil && !fg.Foreground() {
			r.releaseAll(ctx)
			continue
		}
		r.fmu.Lock()
		d := r.f.Tick(now)
		r.fmu.Unlock()
		r.mu.Lock()
		r.res.Last = d.Status
		if d.Press != "" {
			r.res.Presses[d.Press]++
		}
		r.mu.Unlock()
		err := r.send(ctx, now, d)
		if r.o.OnTick != nil {
			r.o.OnTick(now, d)
		}
		if err != nil {
			return fmt.Errorf("combat: input: %w", err)
		}
		if d.Done {
			return d.Err
		}
	}
}

func (r *runner) send(ctx context.Context, now time.Time, d Decision) error {
	if d.DX != 0 || d.DY != 0 {
		if err := r.device(func() error { return r.io.Move(ctx, d.DX, d.DY) }); err != nil {
			return err
		}
	}
	// the movement keys held while the fighter asks for them
	p := r.f.p
	want := map[string]bool{p.Forward: d.Forward, p.Back: d.Back}
	for _, k := range []string{p.StrafeLeft, p.StrafeRight} {
		if k != "" {
			want[k] = want[k] || k == d.Strafe
		}
	}
	for k, on := range want {
		if k == "" {
			continue
		}
		until, held := r.down[k]
		switch {
		case on && !held:
			if err := r.press(ctx, k, time.Time{}); err != nil {
				return err
			}
		case !on && held && until.IsZero():
			if err := r.release(ctx, k); err != nil {
				return err
			}
		}
	}
	if d.Press != "" {
		if _, held := r.down[d.Press]; held {
			return nil // still down from the last press
		}
		return r.press(ctx, d.Press, time.Now().Add(ms(d.HoldMS)))
	}
	return nil
}

// press holds a key until until (zero: until released). It is booked as
// held before the press is sent, so one that reached the game and then
// failed is still let go.
func (r *runner) press(ctx context.Context, key string, until time.Time) error {
	r.down[key] = until
	return r.device(func() error { return r.io.Key(ctx, key, true) })
}

// release lets go of a key; it stays booked as held until that went
// through.
func (r *runner) release(ctx context.Context, key string) error {
	if err := r.device(func() error { return r.io.Key(ctx, key, false) }); err != nil {
		return err
	}
	delete(r.down, key)
	return nil
}

// letGo releases the tapped keys whose time is up.
func (r *runner) letGo(ctx context.Context, now time.Time) error {
	for k, until := range r.down {
		if !until.IsZero() && !now.Before(until) {
			if err := r.release(ctx, k); err != nil {
				return err
			}
		}
	}
	return nil
}

// releaseAll lets go of every key, under a context of its own.
func (r *runner) releaseAll(ctx context.Context) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	for k := range r.down {
		_ = r.release(rctx, k)
	}
}
