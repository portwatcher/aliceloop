package loop

import (
	"errors"
	"fmt"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

var (
	ErrRepeatEvidence = errors.New("stage repeat lacks current observation")
	ErrRepeatLimit    = errors.New("stage repeat iteration limit reached")
)

func (e *Engine) restoreRepeatProgress(p *recipe.Progress) error {
	e.repeatIterations = map[string]int{}
	for _, stage := range e.Recipe.Stages {
		if stage.Repeat == nil {
			continue
		}
		count := 1
		if p != nil {
			count = p.RepeatIterations[stage.ID]
			if count < 1 || count > stage.Repeat.MaxIterations {
				return fmt.Errorf("invalid checkpoint repeat count for stage %s", stage.ID)
			}
		}
		e.repeatIterations[stage.ID] = count
	}
	if p != nil && len(p.RepeatIterations) != len(e.repeatIterations) {
		return fmt.Errorf("checkpoint repeat counters do not match recipe groups")
	}
	return nil
}

// advanceStage evaluates a repeat only on the frame that verified its end
// stage. Unknown observations stop; they never choose the exit branch.
func (e *Engine) advanceStage(state blackboard.WorldState, readings map[string]string, png []byte) error {
	stage := e.Recipe.Stages[e.stageIndex]
	if stage.Repeat == nil {
		e.stageIndex++
		return nil
	}
	again, err := stage.Repeat.Evaluate(readings, e.Recipe.Perception.ROIs)
	if err != nil {
		e.emit("log", "stopped without recovery: "+err.Error(), &state, nil, png)
		return fmt.Errorf("%w: stage %s: %v", ErrRepeatEvidence, stage.ID, err)
	}
	if !again {
		e.emit("log", fmt.Sprintf("stage repeat exited: %s after iteration %d", stage.ID, e.repeatIterations[stage.ID]), &state, nil, png)
		e.stageIndex++
		return nil
	}
	count := e.repeatIterations[stage.ID]
	if count < 1 || count >= stage.Repeat.MaxIterations {
		e.emit("log", "stopped for user: repeat limit reached at "+stage.ID, &state, nil, png)
		return fmt.Errorf("%w: stage %s still requests repetition after %d/%d iterations", ErrRepeatLimit, stage.ID, count, stage.Repeat.MaxIterations)
	}
	for i, candidate := range e.Recipe.Stages {
		if candidate.ID != stage.Repeat.From {
			continue
		}
		e.repeatIterations[stage.ID] = count + 1
		e.stageIndex = i
		// A revisited leg must not reuse localization, a map anchor, or UI
		// progress from the previous pass. Global limits remain untouched.
		if e.nav != nil {
			// A whole group can include a teleport or camera reset. Discard
			// heading, search and calibration state as well as the old fix.
			fresh, err := newNavLoop(e.Recipe)
			if err != nil {
				return err
			}
			e.nav = fresh
		}
		if e.Blackboard != nil {
			e.Blackboard.ClearNavigation()
		}
		e.ui = uiProgress{stage: -1}
		e.esc.stageKey = ""
		e.emit("log", fmt.Sprintf("stage repeat: %s -> %s, iteration %d/%d", stage.ID, candidate.ID, count+1, stage.Repeat.MaxIterations), &state, nil, png)
		return nil
	}
	return fmt.Errorf("repeat target stage %s disappeared", stage.Repeat.From)
}
