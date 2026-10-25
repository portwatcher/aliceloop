package loop

import (
	"errors"
	"fmt"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

var ErrNumericEvidence = errors.New("numeric stage evidence is missing or inconsistent")

type numericHistory struct {
	snapshots map[string]recipe.NumericSnapshot
}

func (h *numericHistory) capture(id string, names []string, readings map[string]string, iteration int) error {
	snapshot, err := recipe.CaptureNumbers(names, readings, iteration)
	if err != nil {
		return fmt.Errorf("%w: stage %s: %v", ErrNumericEvidence, id, err)
	}
	if h.snapshots == nil {
		h.snapshots = map[string]recipe.NumericSnapshot{}
	}
	h.snapshots[id] = snapshot
	return nil
}

func (h *numericHistory) verify(r *recipe.Recipe, counters map[string]int, checks []recipe.NumericDelta, readings map[string]string) ([]recipe.DeltaEvidence, error) {
	var evidence []recipe.DeltaEvidence
	for _, check := range checks {
		iteration, err := numericSnapshotIteration(r, counters, check.Snapshot)
		if err != nil {
			return evidence, fmt.Errorf("%w: %v", ErrNumericEvidence, err)
		}
		snapshot, found := h.snapshots[check.Snapshot]
		if !found || snapshot.Iteration != iteration {
			return evidence, fmt.Errorf("%w: snapshot %s is missing for iteration %d", ErrNumericEvidence, check.Snapshot, iteration)
		}
		result, err := check.Verify(readings, snapshot)
		evidence = append(evidence, result)
		if err != nil {
			return evidence, fmt.Errorf("%w: %v", ErrNumericEvidence, err)
		}
	}
	return evidence, nil
}

// A baseline belongs to its source group's pass. Returning to an earlier
// stage may retain an old record for diagnostics, but cannot verify against it.
func numericSnapshotIteration(r *recipe.Recipe, counters map[string]int, source string) (int, error) {
	positions := map[string]int{}
	for i, stage := range r.Stages {
		positions[stage.ID] = i
	}
	position, found := positions[source]
	if !found {
		return 0, fmt.Errorf("unknown numeric snapshot stage %s", source)
	}
	for end, stage := range r.Stages {
		if stage.Repeat == nil || position < positions[stage.Repeat.From] || position > end {
			continue
		}
		iteration := counters[stage.ID]
		if iteration < 1 || iteration > stage.Repeat.MaxIterations {
			return 0, fmt.Errorf("numeric snapshot %s has an invalid repeat iteration", source)
		}
		return iteration, nil
	}
	return 0, nil
}
