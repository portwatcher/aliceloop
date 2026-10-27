package win32

import (
	"context"
	"fmt"
	"image"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// Foreground activates the titled window before each input of a driver
// whose foreground input runs in another process, such as the console's
// retained elevated helper, which refuses input while another window is in
// front and cannot take the foreground itself. Captures need no focus.
type Foreground struct {
	bridge.TargetDriver
	Title string
}

func (f *Foreground) activate() error {
	h, err := FindWindow(f.Title)
	if err != nil {
		return err
	}
	if err := Activate(h); err != nil {
		return fmt.Errorf("activate %q: %w", f.Title, err)
	}
	return nil
}

func (f *Foreground) Tap(ctx context.Context, x, y int) error {
	if err := f.activate(); err != nil {
		return err
	}
	return f.TargetDriver.Tap(ctx, x, y)
}

func (f *Foreground) Swipe(ctx context.Context, x1, y1, x2, y2, ms int) error {
	if err := f.activate(); err != nil {
		return err
	}
	return f.TargetDriver.Swipe(ctx, x1, y1, x2, y2, ms)
}

func (f *Foreground) KeyTap(ctx context.Context, key string) error {
	if err := f.activate(); err != nil {
		return err
	}
	return f.TargetDriver.KeyTap(ctx, key)
}

func (f *Foreground) KeyHold(ctx context.Context, key string, ms int) error {
	if err := f.activate(); err != nil {
		return err
	}
	return f.TargetDriver.KeyHold(ctx, key, ms)
}

func (f *Foreground) MouseMoveRel(ctx context.Context, dx, dy int) error {
	if err := f.activate(); err != nil {
		return err
	}
	return f.TargetDriver.MouseMoveRel(ctx, dx, dy)
}

// TimedMacro forwards a whole macro to the wrapped driver's own timed run
// after one activation. Without it, every step went through the wrapped
// driver one by one, each with the console's round trip: a 28-step
// rotation planned at 11 s took 20 s live (2026-10-27).
func (f *Foreground) TimedMacro(ctx context.Context, steps []bridge.MacroStep) error {
	m, ok := f.TargetDriver.(bridge.TimedMacro)
	if !ok {
		return bridge.ErrUnsupported
	}
	if err := f.activate(); err != nil {
		return err
	}
	return m.TimedMacro(ctx, steps)
}

func (f *Foreground) Wheel(ctx context.Context, at *image.Point, notches int) error {
	w, ok := f.TargetDriver.(bridge.WheelInput)
	if !ok {
		return fmt.Errorf("%s does not support wheel", f.Name())
	}
	if err := f.activate(); err != nil {
		return err
	}
	return w.Wheel(ctx, at, notches)
}
