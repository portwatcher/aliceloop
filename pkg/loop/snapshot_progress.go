package loop

import (
	"encoding/json"
	"fmt"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// The same current frame must verify both the stage and its numbers. A failed
// capture/check never falls through to input, recovery, or another stage.
func (e *Engine) verifyNumericStage(stage recipe.Stage, state blackboard.WorldState, readings map[string]string, png []byte) error {
	if len(stage.VerifyDelta) == 0 && len(stage.Snapshot) == 0 {
		return nil
	}
	// Subscribers may save evidence after the next controller capture. Retain
	// this observed frame even when a driver reuses its PNG backing buffer.
	png = append([]byte(nil), png...)
	if len(stage.VerifyDelta) > 0 {
		evidence, err := e.numbers.verify(e.Recipe, e.repeatIterations, stage.VerifyDelta, readings)
		data, _ := json.Marshal(evidence)
		e.emit("numeric_delta", string(data), &state, nil, png)
		if err != nil {
			return err
		}
	}
	if len(stage.Snapshot) > 0 {
		iteration, err := numericSnapshotIteration(e.Recipe, e.repeatIterations, stage.ID)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrNumericEvidence, err)
		}
		if err := e.numbers.capture(stage.ID, stage.Snapshot, readings, iteration); err != nil {
			e.emit("numeric_error", err.Error(), &state, nil, png)
			return err
		}
		data, _ := json.Marshal(struct {
			Stage string `json:"stage"`
			recipe.NumericSnapshot
		}{stage.ID, e.numbers.snapshots[stage.ID]})
		e.emit("numeric_snapshot", string(data), &state, nil, png)
	}
	return nil
}

// Restore before connecting a driver. Passed sources require their original
// baseline; a resume can never silently collect it after a consuming action.
func (e *Engine) restoreNumericProgress(p recipe.Progress) error {
	known := map[string]bool{}
	for position, stage := range e.Recipe.Stages {
		if len(stage.Snapshot) == 0 {
			continue
		}
		known[stage.ID] = true
		if e.sourceWasSkipped(position) {
			if _, exists := p.NumericSnapshots[stage.ID]; exists {
				return fmt.Errorf("%w: skipped stage %s has a numeric baseline", ErrNumericEvidence, stage.ID)
			}
			continue
		}
		iteration, err := numericSnapshotIteration(e.Recipe, e.repeatIterations, stage.ID)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrNumericEvidence, err)
		}
		saved, found := p.NumericSnapshots[stage.ID]
		passed := position < p.StageIndex
		if !found {
			if passed || iteration > 1 {
				return fmt.Errorf("%w: checkpoint lacks snapshot %s", ErrNumericEvidence, stage.ID)
			}
			continue
		}
		expected := iteration
		if !passed {
			// A return jump retains only the immediately previous pass until
			// its source is observed again. Future/unvisited records are invalid.
			start := numericGroupStart(e.Recipe, position)
			if start < 0 || p.StageIndex < start || iteration <= 1 {
				return fmt.Errorf("%w: checkpoint has an unobserved future snapshot %s", ErrNumericEvidence, stage.ID)
			}
			expected--
		}
		if saved.Iteration != expected || len(saved.Values) != len(stage.Snapshot) {
			return fmt.Errorf("%w: invalid checkpoint snapshot %s", ErrNumericEvidence, stage.ID)
		}
		if err := e.numbers.capture(stage.ID, stage.Snapshot, saved.Values, saved.Iteration); err != nil {
			return err
		}
	}
	for id := range p.NumericSnapshots {
		if !known[id] {
			return fmt.Errorf("%w: checkpoint has unknown snapshot %s", ErrNumericEvidence, id)
		}
	}
	return nil
}

func numericGroupStart(r *recipe.Recipe, position int) int {
	for end, stage := range r.Stages {
		if stage.Repeat == nil || position > end {
			continue
		}
		for start, candidate := range r.Stages {
			if candidate.ID == stage.Repeat.From && position >= start {
				return start
			}
		}
	}
	return -1
}
