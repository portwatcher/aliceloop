package fight

import (
	"context"
	"fmt"
	"image"
	"slices"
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

// OutcomeStopped: the fight was cut off from outside (the operator's stop
// key, the run's end) before the engine ended it.
const OutcomeStopped = "stopped"

// RunOptions configure a fight's loops.
type RunOptions struct {
	// Perceive takes a captured frame in: it updates the state the facts
	// are read from. An error ends the fight.
	Perceive func(ctx context.Context, img image.Image, at time.Time) error
	// Facts are the facts to judge at now.
	Facts func(now time.Time) Facts
	// Tick is the control period (default 10 ms).
	Tick time.Duration
	// Serial makes capture and input take turns (one connection).
	Serial bool
	// Stop reports an operator's stop, checked every tick.
	Stop func() bool
	// OnTick observes every decision, for the fight's log.
	OnTick func(now time.Time, out Output)
}

// Run fights until the engine is done, the context ends or the game
// fails. One loop captures frames and hands them to Perceive, the other
// asks the engine every tick and sends what it decides. A key is held
// only while the engine keeps listing it, and every key is released
// however the fight ends.
func Run(ctx context.Context, e *Engine, io IO, o RunOptions) (Result, error) {
	if o.Tick <= 0 {
		o.Tick = 10 * time.Millisecond
	}
	r := &runner{e: e, io: io, o: o, down: map[string]time.Time{}}
	pctx, cancel := context.WithCancel(ctx)
	errc := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := r.perceive(pctx); err != nil && pctx.Err() == nil {
			errc <- fmt.Errorf("fight: frame: %w", err)
		}
	}()
	res, err := r.control(ctx, errc)
	cancel()
	wg.Wait()
	r.releaseAll(ctx)
	return res, err
}

type runner struct {
	e  *Engine
	io IO
	o  RunOptions

	dmu sync.Mutex // the driver, when serial
	// down are the keys held, or maybe held (a press that failed half-way),
	// and when to let go: zero for a key the engine holds; control loop
	// only, and releaseAll after it
	down map[string]time.Time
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
		var at time.Time
		if err := r.device(func() error {
			var err error
			// stamped as it starts: a capture takes 45 ms of a 2560x1440
			// window (live, 2026-11-20), and a frame stamped as it ended
			// looked that much newer than the screen it shows, so the
			// camera took moves not on it yet for moves shown and turned
			// in steps a frame apart
			at = time.Now()
			img, err = r.io.Capture(ctx)
			return err
		}); err != nil {
			return err
		}
		if r.o.Perceive != nil {
			if err := r.o.Perceive(ctx, img, at); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *runner) control(ctx context.Context, errc <-chan error) (Result, error) {
	tick := time.NewTicker(r.o.Tick)
	defer tick.Stop()
	fg, _ := r.io.(Foregrounder)
	stopped := Result{Outcome: OutcomeStopped}
	for {
		var now time.Time
		select {
		case <-ctx.Done():
			return stopped, ctx.Err()
		case err := <-errc:
			return stopped, err
		case now = <-tick.C:
		}
		if err := r.letGo(ctx, now); err != nil {
			return stopped, fmt.Errorf("fight: input: %w", err)
		}
		if r.o.Stop != nil && r.o.Stop() {
			return stopped, nil
		}
		if fg != nil && !fg.Foreground() {
			r.releaseAll(ctx)
			continue
		}
		out := r.e.Tick(now, r.o.Facts(now))
		err := r.send(ctx, now, out)
		if r.o.OnTick != nil {
			r.o.OnTick(now, out)
		}
		if err != nil {
			return stopped, fmt.Errorf("fight: input: %w", err)
		}
		if out.Done {
			return out.Result, nil
		}
	}
}

// send makes the game's input match the output: the mouse moved, the keys
// listed held and the others the engine held let go, the taps pressed.
func (r *runner) send(ctx context.Context, now time.Time, out Output) error {
	if out.DX != 0 || out.DY != 0 {
		if err := r.device(func() error { return r.io.Move(ctx, out.DX, out.DY) }); err != nil {
			return err
		}
	}
	for k, until := range r.down {
		if until.IsZero() && !slices.Contains(out.Hold, k) {
			if err := r.release(ctx, k); err != nil {
				return err
			}
		}
	}
	for _, k := range out.Hold {
		if until, held := r.down[k]; !held {
			if err := r.press(ctx, k, time.Time{}); err != nil {
				return err
			}
		} else if !until.IsZero() {
			r.down[k] = time.Time{} // a tap still down becomes the hold
		}
	}
	for _, t := range out.Taps {
		if _, held := r.down[t.Key]; held {
			continue // still down
		}
		if err := r.press(ctx, t.Key, now.Add(ms(t.HoldMS))); err != nil {
			return err
		}
	}
	return nil
}

// press holds a key until until (zero: until the engine stops listing
// it). It is booked as held before the press is sent, so one that reached
// the game and then failed is still let go.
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
