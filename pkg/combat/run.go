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
	// every CheckEveryMS (default 300); nil reads none.
	Check        func(ctx context.Context, img image.Image) (Checks, error)
	CheckEveryMS int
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

	fmu  sync.Mutex           // the fighter
	dmu  sync.Mutex           // the driver, when serial
	down map[string]time.Time // control loop only: held keys and when to let go (zero: until told)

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
		ft := r.f.s.Measure(img)
		if r.o.Check != nil && at.Sub(lastCheck) >= ms(r.o.CheckEveryMS) {
			c, err := r.o.Check(ctx, img)
			if err != nil {
				return err
			}
			checks, lastCheck = c, at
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
		case now = <-tick.C:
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
	if d.DX != 0 {
		if err := r.device(func() error { return r.io.Move(ctx, d.DX, 0) }); err != nil {
			return err
		}
	}
	fwd := r.f.p.Forward
	if _, held := r.down[fwd]; d.Forward && !held {
		if err := r.key(ctx, fwd, true); err != nil {
			return err
		}
		r.down[fwd] = time.Time{}
	} else if !d.Forward && held {
		if t := r.down[fwd]; t.IsZero() {
			delete(r.down, fwd)
			if err := r.key(ctx, fwd, false); err != nil {
				return err
			}
		}
	}
	for _, k := range []string{r.f.p.StrafeLeft, r.f.p.StrafeRight} {
		if k == "" {
			continue
		}
		_, held := r.down[k]
		switch {
		case k == d.Strafe && !held:
			if err := r.key(ctx, k, true); err != nil {
				return err
			}
			r.down[k] = time.Time{}
		case k != d.Strafe && held && r.down[k].IsZero():
			delete(r.down, k)
			if err := r.key(ctx, k, false); err != nil {
				return err
			}
		}
	}
	if d.Press != "" {
		if _, held := r.down[d.Press]; held {
			return nil // still down from the last press
		}
		if err := r.key(ctx, d.Press, true); err != nil {
			return err
		}
		r.down[d.Press] = now.Add(ms(d.HoldMS))
	}
	return nil
}

// letGo releases the tapped keys whose time is up.
func (r *runner) letGo(ctx context.Context, now time.Time) error {
	for k, until := range r.down {
		if !until.IsZero() && !now.Before(until) {
			delete(r.down, k)
			if err := r.key(ctx, k, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *runner) key(ctx context.Context, key string, down bool) error {
	return r.device(func() error { return r.io.Key(ctx, key, down) })
}

// releaseAll lets go of every key, under a context of its own.
func (r *runner) releaseAll(ctx context.Context) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	for k := range r.down {
		_ = r.key(rctx, k, false)
		delete(r.down, k)
	}
}
