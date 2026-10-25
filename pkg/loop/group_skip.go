package loop

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

var ErrGroupEntryEvidence = errors.New("stage group entry lacks valid observed evidence")

// observeGroupEntry runs after explicit safety checks, before stage success or
// any input. Admission is persisted even when skip_when is false, because an
// incomplete first stage may already have consumed resources before a restart.
func (e *Engine) observeGroupEntry(state blackboard.WorldState, readings map[string]string, png []byte) (bool, error) {
	if e.stageIndex >= len(e.Recipe.Stages) {
		return false, nil
	}
	for end, stage := range e.Recipe.Stages {
		p := stage.Repeat
		if p == nil || p.SkipWhen == nil || e.Recipe.Stages[e.stageIndex].ID != p.From {
			continue
		}
		if _, entered := e.groupEntries[stage.ID]; entered {
			return false, nil
		}
		if e.repeatIterations[stage.ID] != 1 {
			return false, fmt.Errorf("%w: group %s has no first-pass admission", ErrGroupEntryEvidence, stage.ID)
		}
		skip, err := p.EvaluateSkip(readings, e.Recipe.Perception.ROIs)
		if err != nil {
			return false, fmt.Errorf("%w: group %s: %v", ErrGroupEntryEvidence, stage.ID, err)
		}
		for i := e.stageIndex; i <= end; i++ {
			if _, found := e.numbers.snapshots[e.Recipe.Stages[i].ID]; found {
				return false, fmt.Errorf("%w: group %s already has a numeric baseline", ErrGroupEntryEvidence, stage.ID)
			}
		}
		proof := recipe.GroupEntry{From: p.From, Iteration: 1, Skipped: skip, Readings: map[string]string{}}
		for _, name := range p.SkipWhen.ROIs() {
			proof.Readings[name] = readings[name]
		}
		if e.groupEntries == nil {
			e.groupEntries = map[string]recipe.GroupEntry{}
		}
		e.groupEntries[stage.ID] = proof
		if skip {
			e.stageIndex = end + 1
		}
		if err := e.checkpoint(); err != nil {
			return false, err
		}
		data, _ := json.Marshal(struct {
			Group string `json:"group"`
			recipe.GroupEntry
		}{stage.ID, proof})
		kind := "group_entered"
		if skip {
			kind = "group_skipped"
		}
		state.ROIReadings = make(map[string]string, len(readings))
		for name, value := range readings {
			state.ROIReadings[name] = value
		}
		e.emit(kind, string(data), &state, nil, append([]byte(nil), png...))
		if skip {
			e.emitPlan(e.finishedStages(), &state)
		}
		return skip, nil
	}
	return false, nil
}

// restoreGroupEntries checks all persisted control-flow proofs before the
// controller is connected. Missing records are only legal before first entry.
func (e *Engine) restoreGroupEntries(p recipe.Progress) error {
	e.groupEntries = map[string]recipe.GroupEntry{}
	known := map[string]bool{}
	for end, stage := range e.Recipe.Stages {
		group := stage.Repeat
		if group == nil || group.SkipWhen == nil {
			continue
		}
		known[stage.ID] = true
		start := -1
		for i, candidate := range e.Recipe.Stages {
			if candidate.ID == group.From {
				start = i
				break
			}
		}
		entry, found := p.GroupEntries[stage.ID]
		iteration := e.repeatIterations[stage.ID]
		if !found {
			if p.StageIndex > start || iteration > 1 {
				return fmt.Errorf("%w: checkpoint lacks admission for %s", ErrGroupEntryEvidence, stage.ID)
			}
			continue
		}
		if start < 0 || p.StageIndex < start || entry.From != group.From || entry.Iteration != 1 || len(entry.Readings) != len(group.SkipWhen.ROIs()) {
			return fmt.Errorf("%w: invalid checkpoint admission for %s", ErrGroupEntryEvidence, stage.ID)
		}
		if entry.Skipped && (p.StageIndex <= end || iteration != 1) {
			return fmt.Errorf("%w: skipped group %s has inconsistent position/iteration", ErrGroupEntryEvidence, stage.ID)
		}
		matched, err := group.EvaluateSkip(entry.Readings, e.Recipe.Perception.ROIs)
		if err != nil || matched != entry.Skipped {
			return fmt.Errorf("%w: checkpoint proof for %s does not verify", ErrGroupEntryEvidence, stage.ID)
		}
		copy := entry
		copy.Readings = map[string]string{}
		for _, name := range group.SkipWhen.ROIs() {
			copy.Readings[name] = entry.Readings[name]
		}
		e.groupEntries[stage.ID] = copy
	}
	for id := range p.GroupEntries {
		if !known[id] {
			return fmt.Errorf("%w: unknown checkpoint group %s", ErrGroupEntryEvidence, id)
		}
	}
	return nil
}

func (e *Engine) sourceWasSkipped(position int) bool {
	for end, stage := range e.Recipe.Stages {
		if stage.Repeat == nil || position > end || !e.groupEntries[stage.ID].Skipped {
			continue
		}
		for start, candidate := range e.Recipe.Stages {
			if candidate.ID == stage.Repeat.From && position >= start {
				return true
			}
		}
	}
	return false
}
