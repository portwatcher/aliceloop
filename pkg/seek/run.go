package seek

import (
	"context"
	"fmt"
	"image"
	"sync"
	"time"
)

// IO is what a seek needs from the game.
type IO interface {
	Capture(ctx context.Context) (image.Image, error)
	Move(ctx context.Context, dx, dy int) error
	Key(ctx context.Context, key string, down bool) error
}

// Foregrounder is an IO that can tell whether the game takes input now.
type Foregrounder interface {
	Foreground() bool
}

// RunOptions configure a seek.
type RunOptions struct {
	// Look reads a frame: the marker's candidates and whether the
	// character has arrived (the recipe's nodes).
	Look func(ctx context.Context, img image.Image) (marks []image.Rectangle, arrived bool, err error)
	// Forward is held while the marker is ahead (default W). TakeOff, when
	// set, is tapped once before the first frame: a flight leg that starts
	// on the ground (AION 2's V).
	Forward, TakeOff string
	// Tick is the control period (default 10 ms).
	Tick time.Duration
	// Serial makes capture and input take turns (one connection).
	Serial bool
	// OnFrame and OnTick observe the seek, for its log.
	OnFrame func(img image.Image, f Frame, at time.Time)
	OnTick  func(now time.Time, d Decision)
}

// Result summarizes a seek.
type Result struct {
	Frames  int     `json:"frames"`
	Seen    int     `json:"seen"`
	Seconds float64 `json:"seconds"`
	Last    Status  `json:"last"`
}

// Run seeks until the seeker is done, the context ends or the game fails.
// The forward key is released however it ends.
func Run(ctx context.Context, s *Seeker, io IO, o RunOptions) (Result, error) {
	if o.Look == nil {
		return Result{}, fmt.Errorf("seek: no way to read the marker")
	}
	if o.Forward == "" {
		o.Forward = "W"
	}
	if o.Tick <= 0 {
		o.Tick = 10 * time.Millisecond
	}
	start := time.Now()
	r := &runner{s: s, io: io, o: o}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer r.release(ctx)
	if o.TakeOff != "" {
		if err := r.tap(ctx, o.TakeOff); err != nil {
			return Result{}, err
		}
	}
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
	r.mu.Lock()
	defer r.mu.Unlock()
	r.res.Seconds = time.Since(start).Seconds()
	return r.res, err
}

type runner struct {
	s  *Seeker
	io IO
	o  RunOptions

	smu  sync.Mutex // the seeker
	dmu  sync.Mutex // the driver, when serial
	held bool       // control loop only: forward is down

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
		marks, arrived, err := r.o.Look(ctx, img)
		if err != nil {
			return err
		}
		b := img.Bounds()
		f := Frame{Marks: marks, W: b.Dx(), H: b.Dy(), Arrived: arrived}
		r.smu.Lock()
		r.s.OnFrame(f, at)
		r.smu.Unlock()
		r.mu.Lock()
		r.res.Frames++
		if len(marks) > 0 {
			r.res.Seen++
		}
		r.mu.Unlock()
		if r.o.OnFrame != nil {
			r.o.OnFrame(img, f, at)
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
		if fg != nil && !fg.Foreground() {
			r.release(ctx)
			continue
		}
		r.smu.Lock()
		d := r.s.Tick(now)
		r.smu.Unlock()
		r.mu.Lock()
		r.res.Last = d.Status
		r.mu.Unlock()
		if r.o.OnTick != nil {
			r.o.OnTick(now, d)
		}
		if d.Done {
			return d.Err
		}
		if err := r.send(ctx, d); err != nil {
			return fmt.Errorf("seek: input: %w", err)
		}
	}
}

func (r *runner) send(ctx context.Context, d Decision) error {
	if d.DX != 0 || d.DY != 0 {
		if err := r.device(func() error { return r.io.Move(ctx, d.DX, d.DY) }); err != nil {
			return err
		}
	}
	if d.Forward != r.held {
		if err := r.device(func() error { return r.io.Key(ctx, r.o.Forward, d.Forward) }); err != nil {
			return err
		}
		r.held = d.Forward
	}
	return nil
}

func (r *runner) tap(ctx context.Context, key string) error {
	if err := r.device(func() error { return r.io.Key(ctx, key, true) }); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
	case <-time.After(80 * time.Millisecond):
	}
	return r.device(func() error { return r.io.Key(context.WithoutCancel(ctx), key, false) })
}

// release lets go of forward, under a context of its own.
func (r *runner) release(ctx context.Context) {
	if !r.held {
		return
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_ = r.device(func() error { return r.io.Key(rctx, r.o.Forward, false) })
	r.held = false
}
