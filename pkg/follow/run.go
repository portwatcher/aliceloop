package follow

import (
	"context"
	"errors"
	"fmt"
	"image"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/map3d"
)

// IO is what a run needs from the game: frames, their fixes, and input.
// Capture runs in its own goroutine beside the input unless the run's
// options say the two must take turns.
type IO interface {
	Capture(ctx context.Context) (image.Image, error)
	Locate(ctx context.Context, img image.Image) (map3d.Fix, error)
	Move(ctx context.Context, dx, dy int) error
	Key(ctx context.Context, key string, down bool) error
}

// ExpectLocator is an IO whose localizer takes the route time (source
// seconds) a frame is expected at: where the route passes one place twice,
// the map then prefers the pass the follower is on.
type ExpectLocator interface {
	LocateAt(ctx context.Context, img image.Image, t float64) (map3d.Fix, error)
}

// Foregrounder is an IO that can tell whether the game takes input now; a
// run pauses with its keys released while it does not.
type Foregrounder interface {
	Foreground() bool
}

// ErrStuck ends a run whose progress along the path has not grown for its
// ProgressTimeout.
var ErrStuck = errors.New("follow: no progress along the route")

// RunOptions configure a run.
type RunOptions struct {
	// Forward is the key held to move; Sprint, when set, is held with it
	// where the follower decides to sprint; TakeOff, when set, is tapped
	// where the route leaves the ground for a flight (AION 2's V).
	Forward, Sprint, TakeOff string
	// Tick is the control period (default 10 ms): small, frequent mouse
	// moves turn the camera smoothly.
	Tick time.Duration
	// Serial makes capture and input take turns, for a driver whose one
	// connection carries both (an elevated helper's pipe).
	Serial bool
	// ProgressTimeout fails the run with ErrStuck when the path progress
	// has not grown by a map unit for this long (0: never).
	ProgressTimeout time.Duration
	// Stop reports an operator's stop, checked every tick; the run ends
	// without an error.
	Stop func() bool
	// Interrupt checks each frame for something to handle first (a popup)
	// and names it; Handle then handles it with the keys released and the
	// control paused.
	Interrupt func(ctx context.Context, img image.Image) (string, error)
	Handle    func(ctx context.Context, name string) error
	// Signals checks each frame for the follower's signals (Params.Signals)
	// and names the ones that show; a signal is reported once when it
	// starts showing, not on every frame it stays.
	Signals func(ctx context.Context, img image.Image) ([]string, error)
	// FixInterval is the least time between two frames given to the
	// localizer (0: as fast as it answers).
	FixInterval time.Duration
	// OnFix, OnTick and OnPause observe the run, for its log.
	OnFix   func(img image.Image, fix map3d.Fix, captured time.Time)
	OnTick  func(now time.Time, d Decision)
	OnPause func(now time.Time, why string)
}

// Result summarizes a run.
type Result struct {
	Arrived    bool     `json:"arrived"`
	Stopped    bool     `json:"stopped,omitempty"`
	Fixes      int      `json:"fixes"`
	Located    int      `json:"located"`
	Interrupts []string `json:"interrupts,omitempty"`
	Last       Status   `json:"last"`
}

// Run drives the follower against the game until it arrives, fails, the
// operator stops it or ctx ends (ctx's error then). One goroutine captures
// and localizes as fast as the localizer answers; the other ticks the
// follower and sends its moves and keys. The keys are released however the
// run ends.
func Run(ctx context.Context, f *Follower, io IO, o RunOptions) (Result, error) {
	if o.Tick <= 0 {
		o.Tick = 10 * time.Millisecond
	}
	r := &runner{f: f, io: io, o: o, held: map[string]bool{}, pauses: make(chan pause)}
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
	res, err := r.control(ctx, errc)
	cancel()
	wg.Wait()
	r.release(ctx)
	r.mu.Lock()
	res.Fixes, res.Located, res.Interrupts = r.fixes, r.located, r.interrupts
	r.mu.Unlock()
	return res, err
}

type runner struct {
	f  *Follower
	io IO
	o  RunOptions

	fmu sync.Mutex // the follower
	dmu sync.Mutex // the driver, when capture and input take turns
	// pauses hands the control loop a pause to hold while an interrupt is
	// handled: it releases the keys, acknowledges and waits for done.
	pauses chan pause
	held   map[string]bool // control loop only, and release after it
	tapUp  time.Time       // control loop only: when the tapped take-off key goes up

	mu             sync.Mutex
	fixes, located int
	interrupts     []string
	// the progress watch, control loop only
	bestL, bestOff    float64
	bestAt, startedAt time.Time
}

type pause struct {
	ack, done chan struct{}
}

func (r *runner) device(f func() error) error {
	if r.o.Serial {
		r.dmu.Lock()
		defer r.dmu.Unlock()
	}
	return f()
}

func (r *runner) perceive(ctx context.Context) error {
	showing := map[string]bool{}
	var lastLocate time.Time
	for ctx.Err() == nil {
		if wait := r.o.FixInterval - time.Since(lastLocate); wait > 0 && !lastLocate.IsZero() {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		var img image.Image
		err := r.device(func() error {
			var err error
			img, err = r.io.Capture(ctx)
			return err
		})
		captured := time.Now()
		if err != nil {
			return err
		}
		if r.o.Interrupt != nil {
			name, err := r.o.Interrupt(ctx, img)
			if err != nil {
				return err
			}
			if name != "" {
				if err := r.interrupt(ctx, name); err != nil {
					return err
				}
				continue // the frame is from before the handling
			}
		}
		if r.o.Signals != nil {
			names, err := r.o.Signals(ctx, img)
			if err != nil {
				return err
			}
			now := map[string]bool{}
			for _, name := range names {
				now[name] = true
				if !showing[name] {
					r.fmu.Lock()
					r.f.OnSignal(name, captured)
					r.fmu.Unlock()
				}
			}
			showing = now
		}
		lastLocate = time.Now()
		var fix map3d.Fix
		if el, ok := r.io.(ExpectLocator); ok {
			r.fmu.Lock()
			t, known := r.f.Expected()
			r.fmu.Unlock()
			if !known {
				t = -1
			}
			fix, err = el.LocateAt(ctx, img, t)
		} else {
			fix, err = r.io.Locate(ctx, img)
		}
		if err != nil {
			return err
		}
		r.mu.Lock()
		r.fixes++
		if fix.Located() {
			r.located++
		}
		r.mu.Unlock()
		r.fmu.Lock()
		err = r.f.OnFix(fix, captured)
		r.fmu.Unlock()
		if r.o.OnFix != nil {
			r.o.OnFix(img, fix, captured)
		}
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

// interrupt pauses the control loop, handles name and resumes.
func (r *runner) interrupt(ctx context.Context, name string) error {
	p := pause{ack: make(chan struct{}), done: make(chan struct{})}
	defer close(p.done)
	select {
	case r.pauses <- p:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-p.ack:
	case <-ctx.Done():
		return ctx.Err()
	}
	r.mu.Lock()
	r.interrupts = append(r.interrupts, name)
	r.mu.Unlock()
	// the follower stops predicting progress while the handler drives the
	// actor, and picks the route up again after it (approach.go)
	r.fmu.Lock()
	r.f.Interrupted(time.Now())
	r.fmu.Unlock()
	defer func() {
		r.fmu.Lock()
		r.f.Resumed(time.Now())
		r.fmu.Unlock()
	}()
	if r.o.Handle == nil {
		return nil
	}
	if err := r.o.Handle(ctx, name); err != nil {
		return fmt.Errorf("follow: handling %s: %w", name, err)
	}
	return nil
}

func (r *runner) control(ctx context.Context, errc <-chan error) (Result, error) {
	tick := time.NewTicker(r.o.Tick)
	defer tick.Stop()
	fg, _ := r.io.(Foregrounder)
	var res Result
	away := false // the game left the front: the follower is interrupted
	for {
		var now time.Time
		select {
		case <-ctx.Done():
			return res, ctx.Err()
		case err := <-errc:
			return res, err
		case p := <-r.pauses:
			r.release(ctx)
			close(p.ack)
			if r.o.OnPause != nil {
				r.o.OnPause(time.Now(), "interrupt")
			}
			select {
			case <-p.done:
			case <-ctx.Done():
				return res, ctx.Err()
			}
			continue
		case now = <-tick.C:
		}
		if r.o.Stop != nil && r.o.Stop() {
			res.Stopped = true
			return res, nil
		}
		if fg != nil && !fg.Foreground() {
			r.release(ctx)
			if !away {
				away = true
				r.fmu.Lock()
				r.f.Interrupted(now)
				r.fmu.Unlock()
			}
			if r.o.OnPause != nil {
				r.o.OnPause(now, "the game is not in front")
			}
			continue
		}
		if away {
			away = false
			r.fmu.Lock()
			r.f.Resumed(now)
			r.fmu.Unlock()
		}
		r.fmu.Lock()
		d := r.f.Tick(now)
		r.fmu.Unlock()
		res.Last = d.Status
		err := r.send(ctx, d)
		if r.o.OnTick != nil {
			r.o.OnTick(now, d)
		}
		if err != nil {
			return res, fmt.Errorf("follow: input: %w", err)
		}
		if d.Done {
			res.Arrived = d.Err == nil
			return res, d.Err
		}
		if err := r.progress(now, d.Status); err != nil {
			return res, err
		}
	}
}

// progress fails a run whose path progress has stalled.
func (r *runner) progress(now time.Time, st Status) error {
	if r.o.ProgressTimeout <= 0 || r.f.p.Hold || st.Mode == "" {
		return nil
	}
	if r.startedAt.IsZero() {
		r.startedAt, r.bestL, r.bestAt = now, st.L, now
	}
	switch {
	case st.Reacquire:
		r.bestAt = now // waiting for a fix after an interruption is not a stall
	case st.Approach:
		// walking back: getting closer to the route is progress
		if r.bestOff == 0 || st.Offset <= r.bestOff-1 {
			r.bestOff, r.bestAt = st.Offset, now
		}
	case st.L >= r.bestL+1:
		r.bestL, r.bestAt, r.bestOff = st.L, now, 0
	}
	if now.Sub(r.bestAt) > r.o.ProgressTimeout {
		return fmt.Errorf("%w for %s at %.1f map units of path", ErrStuck, r.o.ProgressTimeout, st.L)
	}
	return nil
}

func (r *runner) send(ctx context.Context, d Decision) error {
	var err error
	if !r.tapUp.IsZero() && !time.Now().Before(r.tapUp) {
		r.tapUp = time.Time{}
		r.up(ctx, r.o.TakeOff)
	}
	if d.TakeOff && r.o.TakeOff != "" && r.tapUp.IsZero() {
		if err = r.key(ctx, r.o.TakeOff, true); err != nil {
			return err
		}
		r.tapUp = time.Now().Add(80 * time.Millisecond)
	}
	if d.DX != 0 || d.DY != 0 {
		err = r.device(func() error { return r.io.Move(ctx, d.DX, d.DY) })
	}
	if err == nil && d.Forward {
		err = r.key(ctx, r.o.Forward, true)
	}
	if err == nil && d.Forward && d.Sprint {
		err = r.key(ctx, r.o.Sprint, true)
	}
	if !d.Forward || !d.Sprint {
		r.up(ctx, r.o.Sprint)
	}
	if !d.Forward {
		r.up(ctx, r.o.Forward)
	}
	return err
}

func (r *runner) key(ctx context.Context, key string, down bool) error {
	if key == "" || r.held[key] == down {
		return nil
	}
	r.held[key] = down
	return r.device(func() error { return r.io.Key(ctx, key, down) })
}

// up releases a key, under a context of its own: a run that ends because
// its context did still lets go of the keys.
func (r *runner) up(ctx context.Context, key string) {
	if !r.held[key] {
		return
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_ = r.key(rctx, key, false)
}

func (r *runner) release(ctx context.Context) {
	r.up(ctx, r.o.TakeOff)
	r.tapUp = time.Time{}
	r.up(ctx, r.o.Sprint)
	r.up(ctx, r.o.Forward)
}
