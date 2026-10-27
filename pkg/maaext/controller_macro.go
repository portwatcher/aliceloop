package maaext

import (
	"context"
	"fmt"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/node"
)

// Macro runs the steps through the driver's timed macro when it has one
// (the console runs the whole sequence on the retained controller);
// otherwise one primitive at a time, which keeps the order but adds the
// adapter's latency to every step.
func (c *DriverController) Macro(steps []node.MacroStep) error {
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
			return m.TimedMacro(ctx, out)
		}
		for _, s := range out {
			var err error
			switch {
			case s.WaitMS > 0:
				err = bridge.Wait(ctx, time.Duration(s.WaitMS)*time.Millisecond)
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
	if !c.call(run) {
		return fmt.Errorf("macro of %d steps: %w", len(steps), c.LastError())
	}
	return nil
}

// Move sends one relative mouse movement through the driver.
func (c *DriverController) Move(dx, dy int) error {
	if !c.call(func(ctx context.Context) error { return c.Driver.MouseMoveRel(ctx, dx, dy) }) {
		return fmt.Errorf("move %d,%d: %w", dx, dy, c.LastError())
	}
	return nil
}
