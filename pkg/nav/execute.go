package nav

import (
	"context"
	"fmt"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// Execute sends a steering command to an AliceLoop driver: the key holds,
// key taps, relative mouse moves and waits that ground steering emits. The
// pipeline path sends the same steps through Maa's controller instead.
func Execute(ctx context.Context, d bridge.TargetDriver, c Choice) error {
	for _, s := range c.Steps {
		var err error
		switch s.Action {
		case "key_hold":
			err = d.KeyHold(ctx, s.Key, s.DurationMS)
		case "key_tap":
			for i := 0; i < max(1, s.Repeat) && err == nil; i++ {
				if i > 0 {
					err = bridge.Wait(ctx, time.Duration(s.IntervalMS)*time.Millisecond)
				}
				if err == nil {
					err = d.KeyTap(ctx, s.Key)
				}
			}
		case "key_down", "key_up":
			t, ok := d.(bridge.KeyToggle)
			if !ok {
				err = fmt.Errorf("steering step %s needs a driver that presses and releases keys separately", s.Action)
			} else if s.Action == "key_down" {
				err = t.KeyDown(ctx, s.Key)
			} else {
				err = t.KeyUp(ctx, s.Key)
			}
		case "mouse_move_rel":
			err = d.MouseMoveRel(ctx, s.DX, s.DY)
		case "wait":
			err = bridge.Wait(ctx, time.Duration(s.DurationMS)*time.Millisecond)
		default:
			err = fmt.Errorf("steering step %s is not supported by %s", s.Action, d.Name())
		}
		if err != nil {
			return err
		}
	}
	return nil
}
