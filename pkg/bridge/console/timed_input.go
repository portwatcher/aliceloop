package console

import (
	"context"
	"fmt"
	"image"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

var (
	_ bridge.TimedMouseMover = (*Driver)(nil)
	_ bridge.TimedWheelInput = (*Driver)(nil)
)

// TimedMouseMove transports one bounded movement instead of one remote run
// for each curve segment. The retained controller's runner creates the curve.
func (d *Driver) TimedMouseMove(ctx context.Context, dx, dy, durationMS int) error {
	if durationMS > bridge.MaxTimedInputMS {
		return fmt.Errorf("timed movement exceeds %dms", bridge.MaxTimedInputMS)
	}
	_, _, err := d.execute(ctx, recipe.Step{Action: "mouse_move_rel", DX: dx, DY: dy, DurationMS: durationMS}, false)
	return err
}

// TimedWheel transports one bounded sequence. execute preserves cursor-relative
// nil positions, converts captured positions once, and sets timing exact so the
// remote runner does not jitter the caller's interval again.
func (d *Driver) TimedWheel(ctx context.Context, at *image.Point, notches, intervalMS int) error {
	if at != nil && *at == (image.Point{}) {
		return fmt.Errorf("console wheel cannot represent an explicit origin position")
	}
	step := recipe.Step{Action: "wheel", DY: notches, IntervalMS: intervalMS}
	if err := step.Validate(); err != nil {
		return err
	}
	if primitiveTimeout(step)-15*time.Second > bridge.MaxTimedInputMS*time.Millisecond {
		return fmt.Errorf("timed wheel sequence exceeds %dms", bridge.MaxTimedInputMS)
	}
	if at != nil {
		step.X, step.Y = at.X, at.Y
	}
	_, _, err := d.execute(ctx, step, at != nil)
	return err
}

func primitiveTimeout(step recipe.Step) time.Duration {
	ms := int64(step.DurationMS)
	if step.Action == "wheel" {
		n := int64(step.DY)
		if n < 0 {
			n = -n
		}
		ms = max(0, n-1) * int64(step.IntervalMS)
	}
	return time.Duration(ms)*time.Millisecond + 15*time.Second
}
