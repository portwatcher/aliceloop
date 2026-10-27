package maaext

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/node"
)

// Macro runs the steps through the driver's timed macro when it has one
// (the console runs the whole sequence on the retained controller);
// otherwise one primitive at a time, which keeps the order but adds the
// adapter's latency to every step. A nil ctx uses the controller's own; an
// observed macro passes the context its watch cancels.
func (c *DriverController) Macro(ctx context.Context, steps []node.MacroStep) error {
	out := make([]bridge.MacroStep, 0, len(steps))
	for _, s := range steps {
		if s.Key == nil {
			out = append(out, bridge.MacroStep{WaitMS: s.WaitMS})
			continue
		}
		key, err := c.keyName(int32(*s.Key))
		if err != nil {
			c.fail(err)
			return err
		}
		out = append(out, bridge.MacroStep{Key: key, HoldMS: s.HoldMS})
	}
	if _, err := bridge.MacroDuration(out); err != nil {
		c.fail(err)
		return err
	}
	run := func(ctx context.Context) error {
		if m, ok := c.Driver.(bridge.TimedMacro); ok {
			if err := m.TimedMacro(ctx, out); !errors.Is(err, bridge.ErrUnsupported) {
				return err
			}
		}
		return c.primitives(ctx, out)
	}
	if !c.callFrom(ctx, run) {
		return fmt.Errorf("macro of %d steps: %w", len(steps), c.LastError())
	}
	return nil
}

// primitives sends the steps one by one. A driver with KeyToggle holds a
// key with down and up events around a local wait, so one whose calls
// serialize (the elevated helper's pipe) stays free for captures while the
// key is down.
func (c *DriverController) primitives(ctx context.Context, steps []bridge.MacroStep) error {
	toggle, _ := c.Driver.(bridge.KeyToggle)
	for _, s := range steps {
		var err error
		switch {
		case s.WaitMS > 0:
			err = bridge.Wait(ctx, time.Duration(s.WaitMS)*time.Millisecond)
		case s.HoldMS > 0 && toggle != nil:
			err = holdToggled(ctx, toggle, s.Key, s.HoldMS)
		case s.HoldMS > 0:
			err = c.Driver.KeyHold(ctx, s.Key, s.HoldMS)
		default:
			err = c.Driver.KeyTap(ctx, s.Key)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// holdToggled releases the key even after cancellation, within a bound.
func holdToggled(ctx context.Context, t bridge.KeyToggle, key string, ms int) error {
	if err := t.KeyDown(ctx, key); err != nil {
		return err
	}
	wait := bridge.Wait(ctx, time.Duration(ms)*time.Millisecond)
	release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	return errors.Join(wait, t.KeyUp(release, key))
}

// Move sends one relative mouse movement through the driver.
func (c *DriverController) Move(dx, dy int) error {
	if !c.call(func(ctx context.Context) error { return c.Driver.MouseMoveRel(ctx, dx, dy) }) {
		return fmt.Errorf("move %d,%d: %w", dx, dy, c.LastError())
	}
	return nil
}
