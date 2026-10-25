package loop

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// ErrReflexStopped ends this run after a selected terminal reflex, whether
// its bounded cleanup succeeded or failed. It never denotes task completion.
var ErrReflexStopped = errors.New("run stopped after terminal reflex")

// runStopReflex is entered only for an already selected observed reflex. Its
// parent is the run context, not the expiring stage context. This permits only
// the declared cleanup to finish; cancellation of the run still stops input.
func (e *Engine) runStopReflex(parent context.Context, c recipe.Choice) error {
	ctx, cancel := context.WithTimeout(parent, time.Duration(c.StopTimeoutMS)*time.Millisecond)
	defer cancel()
	e.inInterrupt = true
	defer func() { e.inInterrupt = false }()
	e.pendingReflex = nil
	state := e.Blackboard.Snapshot()
	e.emit("reflex_stop", "terminal reflex selected: "+c.ID, &state, nil, nil)
	// The previous macro may have spent time releasing a held input. Recheck
	// safety before cleanup's first input, including after that release gap.
	err := stopReflexContextError(ctx)
	if err == nil && e.Runner.BeforeStep != nil {
		err = e.Runner.BeforeStep(ctx, 0, c.Steps[0])
	}
	if err == nil {
		err = stopReflexContextError(ctx)
	}
	if err == nil {
		e.markFired(c)
		err = e.Runner.Execute(ctx, c)
	}
	err = errors.Join(err, stopReflexContextError(ctx))
	if err == nil {
		e.reflexes++
		e.Blackboard.SetLastAction(c.ID)
		e.noteExecuted(c, true)
		e.nav.executed(c, nil)
		e.emit("reflex_stop", "terminal reflex inputs finished; run remains incomplete: "+c.ID, &state, nil, nil)
		return fmt.Errorf("%w: %s", ErrReflexStopped, c.ID)
	}
	e.emit("reflex_stop", "terminal reflex stopped without resuming: "+c.ID+": "+err.Error(), &state, nil, nil)
	return errors.Join(fmt.Errorf("%w: %s", ErrReflexStopped, c.ID), err)
}

func stopReflexContextError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}
