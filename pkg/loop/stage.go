package loop

import (
	"context"
	"errors"
	"fmt"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
)

// verifyStage advances the current stage when its until condition is
// observed, or, with arrived, when a navigation leg without until has
// reached its target. It reports whether the stage changed and checkpoints
// the new index.
func (e *Engine) verifyStage(state blackboard.WorldState, readings map[string]string, png []byte, arrived bool) (bool, error) {
	r := e.Recipe
	if e.stageIndex >= len(r.Stages) {
		return false, nil
	}
	stage := r.Stages[e.stageIndex]
	switch {
	case arrived && stage.Until == nil && stage.Navigate != nil:
	case !arrived && stage.Until != nil && stage.Until.Match(readings, state.LastAction):
	default:
		return false, nil
	}
	if err := e.verifyNumericStage(stage, state, readings, png); err != nil {
		return false, err
	}
	message := "stage verified: " + stage.ID
	if arrived {
		message = "stage arrived: " + stage.ID
	}
	e.emit("log", message, &state, nil, png)
	if err := e.advanceStage(state, readings, png); err != nil {
		return false, err
	}
	e.emitPlan(false, &state)
	return true, e.checkpoint()
}

// finishedStages reports whether a staged recipe has verified its last stage.
func (e *Engine) finishedStages() bool {
	return len(e.Recipe.Stages) > 0 && e.stageIndex == len(e.Recipe.Stages)
}

// runPendingReflex executes the reflex that interrupted a macro. It reports
// whether the reflex completed the run.
func (e *Engine) runPendingReflex(ctx context.Context, state blackboard.WorldState, png []byte) (bool, error) {
	rc := *e.pendingReflex
	e.pendingReflex = nil
	if rc.StopAfter {
		return false, fmt.Errorf("%w: terminal reflex requires the run cleanup context", ErrReflexStopped)
	}
	e.inInterrupt = true
	e.markFired(rc)
	err := e.Runner.Execute(ctx, rc)
	e.inInterrupt = false
	if err != nil {
		if errors.Is(err, actuator.ErrInputRelease) {
			return false, err
		}
		if errors.Is(err, actuator.ErrConditionTimeout) {
			e.emit("log", "observation timeout; skipped remaining steps: "+rc.ID, &state, nil, png)
			return false, nil
		}
		return false, err
	}
	e.reflexes++
	e.Blackboard.SetLastAction(rc.ID)
	e.noteExecuted(rc, true)
	e.nav.executed(rc, nil)
	e.emit("log", "reflex input attempted: "+rc.ID, &state, nil, png)
	if rc.Complete {
		e.stageIndex = len(e.Recipe.Stages)
		e.completedChoice = true
		return true, nil
	}
	return false, nil
}
