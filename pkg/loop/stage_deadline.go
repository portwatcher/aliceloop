package loop

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrStageDeadline is a terminal wall-clock bound, never a recovery request.
var ErrStageDeadline = errors.New("stage deadline exceeded")

func (e *Engine) stageDeadlineCause() error {
	return fmt.Errorf("%w: stage %s exceeded %dms without completing: %w", ErrStageDeadline, e.esc.stageKey, e.esc.cfg.StageTimeoutMS, context.DeadlineExceeded)
}

// stageContext shares one absolute deadline across every operation in a live
// stage. Recreating a tick context does not extend it. A new stage/repeat pass
// starts before its first capture, rather than after expensive recognition.
// Offline simulations retain their existing virtual tick clock.
func (e *Engine) stageContext(parent context.Context) (context.Context, context.CancelFunc) {
	if !e.Realtime || e.esc.cfg.StageTimeoutMS <= 0 {
		return parent, func() {}
	}
	if e.currentStageKey() != e.esc.stageKey {
		now := time.Now()
		e.beginEscalationStage(now)
		// The previous stage's world frame must not start this stage's clock.
		e.esc.stageStart, e.esc.lastKnown = now, now
	}
	deadline := e.esc.stageStart.Add(time.Duration(e.esc.cfg.StageTimeoutMS) * time.Millisecond)
	return context.WithDeadlineCause(parent, deadline, e.stageDeadlineCause())
}

// Check wall time as well as ctx.Err so a delayed timer callback cannot allow
// another input/recovery, or turn a late synchronous capture into completion.
func (e *Engine) stageContextError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		if cause := context.Cause(ctx); errors.Is(cause, ErrStageDeadline) {
			return cause
		}
		return err
	}
	if e.Realtime && e.esc.cfg.StageTimeoutMS > 0 && !e.esc.stageStart.IsZero() &&
		!time.Now().Before(e.esc.stageStart.Add(time.Duration(e.esc.cfg.StageTimeoutMS)*time.Millisecond)) {
		return e.stageDeadlineCause()
	}
	return nil
}

func stageContextResult(ctx context.Context, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		if cause := context.Cause(ctx); errors.Is(cause, ErrStageDeadline) {
			// Preserve controller release/cleanup errors attached to the cause.
			return errors.Join(cause, err)
		}
	}
	return err
}
