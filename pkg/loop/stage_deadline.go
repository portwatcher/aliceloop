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

func (e *Engine) nextStageDeadline() (time.Time, error) {
	var deadline time.Time
	var cause error
	if e.esc.cfg.StageTimeoutMS > 0 {
		deadline = e.esc.stageStart.Add(time.Duration(e.esc.cfg.StageTimeoutMS) * time.Millisecond)
		cause = e.stageDeadlineCause()
	}
	if progress := e.progressDeadline(); !progress.IsZero() && (deadline.IsZero() || progress.Before(deadline)) {
		deadline, cause = progress, e.progressDeadlineCause()
	}
	return deadline, cause
}

// stageContext shares the earlier absolute/progress bound across every live
// operation. Ordinary ticks cannot extend either clock; only verified distance
// improvement advances the progress bound. A new stage/repeat pass starts before
// its first capture. Offline simulations retain their virtual tick clock.
func (e *Engine) stageContext(parent context.Context) (context.Context, context.CancelFunc) {
	if !e.Realtime || e.esc.cfg.StageTimeoutMS <= 0 && e.esc.cfg.ProgressTimeoutMS <= 0 {
		return parent, func() {}
	}
	if e.currentStageKey() != e.esc.stageKey {
		now := time.Now()
		e.beginEscalationStage(now)
		// The previous stage's world frame must not start this stage's clock.
		e.esc.stageStart, e.esc.lastKnown = now, now
		e.esc.progress.at = now
	}
	deadline, cause := e.nextStageDeadline()
	return context.WithDeadlineCause(parent, deadline, cause)
}

// Check wall time as well as ctx.Err so a delayed timer callback cannot allow
// another input/recovery, or turn a late synchronous capture into completion.
func (e *Engine) stageContextError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		if cause := context.Cause(ctx); errors.Is(cause, ErrStageDeadline) || errors.Is(cause, ErrProgressDeadline) {
			return cause
		}
		return err
	}
	if e.Realtime && !e.esc.stageStart.IsZero() {
		if deadline, cause := e.nextStageDeadline(); !deadline.IsZero() && !time.Now().Before(deadline) {
			return cause
		}
	}
	return nil
}

func stageContextResult(ctx context.Context, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		if cause := context.Cause(ctx); errors.Is(cause, ErrStageDeadline) || errors.Is(cause, ErrProgressDeadline) {
			// Preserve controller release/cleanup errors attached to the cause.
			return errors.Join(cause, err)
		}
	}
	return err
}
