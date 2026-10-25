package actuator

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

var ErrConditionTimeout = errors.New("observation was not confirmed before timeout")

func (r *Runner) waitUntil(ctx context.Context, condition recipe.Condition, timeout time.Duration) error {
	if r.EvaluateCondition == nil {
		return fmt.Errorf("wait_until needs a condition observer")
	}
	if r.BeginConditionWait != nil {
		r.BeginConditionWait()
	}
	interval := r.PollInterval
	if interval <= 0 {
		interval = 50 * time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		matched, err := r.EvaluateCondition(ctx, condition)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return ErrConditionTimeout
		}
		if matched {
			return nil
		}
		// Offline actions do not advance wall time. A cue absent from the
		// current synthetic state is a timeout, never an assumed success.
		if !r.Realtime {
			return ErrConditionTimeout
		}
		if r.DuringStep != nil {
			if err := r.DuringStep(ctx); err != nil {
				return err
			}
		}
		if err := bridge.Wait(ctx, min(interval, time.Until(deadline))); err != nil {
			return err
		}
	}
}
