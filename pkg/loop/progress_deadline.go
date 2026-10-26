package loop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"time"
)

// ErrProgressDeadline is terminal, including when recovery is configured.
var ErrProgressDeadline = errors.New("progress deadline exceeded")

type goalProgressKey struct {
	leg, target, units string
	frameSize          image.Point
}

type goalProgressClock struct {
	at, observedAt time.Time
	best           map[goalProgressKey]float64
}

func (e *Engine) progressDeadlineCause() error {
	return fmt.Errorf("%w: stage %s had no verified goal-directed progress for %dms: %w", ErrProgressDeadline, e.esc.stageKey, e.esc.cfg.ProgressTimeoutMS, context.DeadlineExceeded)
}

func (e *Engine) progressDeadline() time.Time {
	if e.esc.cfg.ProgressTimeoutMS <= 0 || e.esc.progress.at.IsZero() {
		return time.Time{}
	}
	return e.esc.progress.at.Add(time.Duration(e.esc.cfg.ProgressTimeoutMS) * time.Millisecond)
}

func (e *Engine) progressDeadlineError(now time.Time) error {
	if deadline := e.progressDeadline(); !deadline.IsZero() && !now.Before(deadline) {
		return e.progressDeadlineCause()
	}
	return nil
}

// Renewal runs between operations, never while another operation owns current.
// Recheck the saved OLD wall bound after building the replacement: timer
// callbacks may be delayed, and clock.at already contains the proposed update.
func (e *Engine) renewedProgressContext(parent, current context.Context, oldDeadline time.Time, oldCause error) (context.Context, context.CancelFunc, error) {
	if err := e.stageContextError(current); err != nil {
		return nil, nil, err
	}
	next, cancel := e.stageContext(parent)
	if err := e.stageContextError(current); err != nil {
		cancel()
		return nil, nil, err
	}
	if !oldDeadline.IsZero() && !time.Now().Before(oldDeadline) {
		cancel()
		return nil, nil, oldCause
	}
	return next, cancel, nil
}

// observeGoalProgress accepts evidence only before the OLD deadline. The first
// fix is a baseline, not progress. Each target/frame has a historical best so
// moving away then returning, switching targets, or resizing cannot renew time.
// No distance signal means the initial deadline remains in effect.
func (e *Engine) observeGoalProgress(ctx context.Context, now time.Time) (bool, error) {
	if e.esc.cfg.ProgressTimeoutMS <= 0 {
		return false, nil
	}
	e.beginEscalationStage(now)
	if err := e.stageContextError(ctx); err != nil {
		return false, err
	}
	if err := e.progressDeadlineError(now); err != nil {
		return false, err
	}
	p := e.navigationProgress()
	n := e.nav
	if !p.active || !p.valid || !p.view.DistanceKnown || p.view.Status.TargetID == "" ||
		math.IsNaN(p.view.Distance) || math.IsInf(p.view.Distance, 0) || p.view.Distance < 0 {
		return false, nil
	}
	clock := &e.esc.progress
	at := n.observedAt
	if at.IsZero() || at.After(now) || at.Before(e.esc.stageStart) || !at.After(clock.observedAt) {
		return false, nil
	}
	clock.observedAt = at
	key := goalProgressKey{leg: p.leg, target: p.view.Status.TargetID, units: p.view.Status.Units}
	if e.Runner != nil {
		key.frameSize = e.Runner.FrameSize
	}
	if clock.best == nil {
		clock.best = map[goalProgressKey]float64{}
	}
	best, known := clock.best[key]
	if !known {
		clock.best[key] = p.view.Distance
		return false, nil
	}
	// Keep the previous confirmed best until cumulative improvement clears
	// the same spatial noise floor used by this navigation leg.
	if best-p.view.Distance < p.threshold || !at.After(clock.at) {
		return false, nil
	}
	clock.best[key], clock.at = p.view.Distance, at
	return true, nil
}
