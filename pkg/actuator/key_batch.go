package actuator

import (
	"context"
	"fmt"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// keyBatch recognizes only explicit, exact waits between single taps of one
// key. Different keys, conditions, holds and all other steps are barriers. In
// particular, it cannot swallow a role-confirmation wait_until. Unsupported or
// longer chains keep their original locally checked execution.
func keyBatch(steps []recipe.Step) (intervals []int, consumed int) {
	if len(steps) < 3 || !singleKeyTap(steps[0]) {
		return nil, 0
	}
	for i := 1; i+1 < len(steps); i += 2 {
		wait, next := steps[i], steps[i+1]
		if wait.Action != "wait" || wait.Timing != "exact" || wait.Validate() != nil ||
			!singleKeyTap(next) || next.Key != steps[0].Key {
			break
		}
		candidate := append(intervals, wait.DurationMS)
		if _, err := bridge.KeyTapBatchDuration(candidate); err != nil {
			return nil, 0
		}
		intervals, consumed = candidate, i+2
	}
	return intervals, consumed
}

func singleKeyTap(s recipe.Step) bool {
	return s.Action == "key_tap" && s.Key != "" && s.Repeat <= 1 && s.Validate() == nil
}

// Do not opportunistically batch the suffix of a chain rejected as too long.
func startsKeyBatch(steps []recipe.Step, i int) bool {
	return i < 2 || !singleKeyTap(steps[i-2]) || steps[i-2].Key != steps[i].Key ||
		steps[i-1].Action != "wait" || steps[i-1].Timing != "exact" || steps[i-1].Validate() != nil
}

func (r *Runner) executeKeyBatch(ctx context.Context, d bridge.TimedKeyTapBatch, index int, step recipe.Step, intervals []int) error {
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if r.BeforeStep != nil {
			return r.BeforeStep(ctx, index, step)
		}
		if r.DuringStep != nil {
			return r.DuringStep(ctx)
		}
		return nil
	}
	if err := check(); err != nil {
		return err
	}
	if err := d.TimedKeyTapBatch(ctx, step.Key, intervals); err != nil {
		return fmt.Errorf("key batch: %w", err)
	}
	// This also runs when the batch is the macro's last action. A returned
	// input acknowledgement is never treated as its after-action observation.
	return check()
}
