package maaext

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/node"
)

// Macro sends the steps one primitive at a time through the driver, in
// order, with local waits between them. A nil ctx uses the controller's
// own; an observed macro passes the context its watch cancels.
func (c *DriverController) Macro(ctx context.Context, steps []node.MacroStep) error {
	if _, err := node.ValidateMacro(steps); err != nil {
		c.fail(err)
		return err
	}
	out := make([]bridge.MacroStep, 0, len(steps))
	for _, s := range steps {
		if len(s.Chord) > 0 {
			keys := make([]string, 0, len(s.Chord))
			for _, code := range s.Chord {
				key, err := c.keyName(int32(code))
				if err != nil {
					c.fail(err)
					return err
				}
				keys = append(keys, key)
			}
			out = append(out, bridge.MacroStep{Chord: keys, HoldMS: s.HoldMS})
			continue
		}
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
	// Refuse before any input if a later chord cannot be executed.
	if _, ok := c.Driver.(bridge.KeyToggle); !ok {
		for _, s := range out {
			if len(s.Chord) > 0 {
				return fmt.Errorf("%s does not support simultaneous key chords", c.Driver.Name())
			}
		}
	}
	if !c.callFrom(ctx, func(ctx context.Context) error { return c.primitives(ctx, out) }) {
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
		case len(s.Chord) > 0:
			err = holdDriverChord(ctx, c.Driver, toggle, s.Chord, max(s.HoldMS, bridge.MacroTapMS))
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
