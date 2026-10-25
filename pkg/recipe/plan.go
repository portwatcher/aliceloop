package recipe

import "fmt"

// PlanItem is one macro task in the tracker the planner writes after
// clarification. Items reference stage IDs or ordered task choices, so the
// engine can derive their status from checkpointed progress.
type PlanItem struct {
	ID       string   `yaml:"id" json:"id"`
	Title    string   `yaml:"title" json:"title"`
	Detail   string   `yaml:"detail,omitempty" json:"detail,omitempty"`
	Stages   []string `yaml:"stages,omitempty" json:"stages,omitempty"`
	Tasks    []string `yaml:"tasks,omitempty" json:"tasks,omitempty"`
	Evidence string   `yaml:"evidence,omitempty" json:"evidence,omitempty"`
}

// PlanStatus is a tracker row: pending, in_progress, or completed.
type PlanStatus struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Detail   string `json:"detail,omitempty"`
	Evidence string `json:"evidence,omitempty"`
	Status   string `json:"status"`
}

const MaxPlanItems = 32

func (r Recipe) validatePlan(stageIDs map[string]bool) error {
	if len(r.Plan) > MaxPlanItems {
		return fmt.Errorf("plan has more than %d items", MaxPlanItems)
	}
	tasks := map[string]bool{}
	for _, id := range r.Tasks {
		tasks[id] = true
	}
	ids := map[string]bool{}
	for _, item := range r.Plan {
		if item.ID == "" || len(item.ID) > 64 || ids[item.ID] {
			return fmt.Errorf("invalid or duplicate plan item ID %q", item.ID)
		}
		ids[item.ID] = true
		if item.Title == "" || len(item.Title) > 200 {
			return fmt.Errorf("plan item %s needs a title of 1–200 characters", item.ID)
		}
		if len(item.Detail) > 1000 || len(item.Evidence) > 500 {
			return fmt.Errorf("plan item %s detail or evidence too long", item.ID)
		}
		for _, stage := range item.Stages {
			if !stageIDs[stage] {
				return fmt.Errorf("plan item %s refers to unknown stage %q", item.ID, stage)
			}
		}
		for _, task := range item.Tasks {
			if !tasks[task] {
				return fmt.Errorf("plan item %s refers to %q, which is not an ordered task", item.ID, task)
			}
		}
	}
	return nil
}

// EffectivePlan returns the recipe's plan, or one derived item per stage,
// per ordered task, or for the whole routine when neither exists.
func (r Recipe) EffectivePlan() []PlanItem {
	if len(r.Plan) > 0 {
		return r.Plan
	}
	var plan []PlanItem
	switch {
	case len(r.Stages) > 0:
		for _, stage := range r.Stages {
			plan = append(plan, PlanItem{ID: stage.ID, Title: stage.ID, Stages: []string{stage.ID}})
		}
	case len(r.Tasks) > 0:
		seen := map[string]bool{}
		for _, id := range r.Tasks {
			if seen[id] {
				continue
			}
			seen[id] = true
			title := id
			for _, c := range r.Choices {
				if c.ID == id && c.Description != "" {
					title = c.Description
				}
			}
			plan = append(plan, PlanItem{ID: id, Title: title, Tasks: []string{id}})
		}
	default:
		title := r.Description
		if title == "" {
			title = r.Name
		}
		plan = append(plan, PlanItem{ID: r.Name, Title: title})
	}
	return plan
}

// TrackPlan derives tracker rows from the stage index, the ordered task
// index, and whether the run has completed. A row is in progress while any
// of its references is current or only some have finished.
func (r Recipe) TrackPlan(stageIndex, taskIndex int, completed bool) []PlanStatus {
	stagePos := map[string]int{}
	for i, stage := range r.Stages {
		stagePos[stage.ID] = i
	}
	repeatEnd := map[int]int{}
	for end, stage := range r.Stages {
		if stage.Repeat != nil {
			for pos := stagePos[stage.Repeat.From]; pos <= end; pos++ {
				repeatEnd[pos] = end
			}
		}
	}
	items := r.EffectivePlan()
	out := make([]PlanStatus, 0, len(items))
	for _, item := range items {
		row := PlanStatus{ID: item.ID, Title: item.Title, Detail: item.Detail, Evidence: item.Evidence, Status: "pending"}
		done, active, total := 0, false, 0
		for _, id := range item.Stages {
			total++
			pos := stagePos[id]
			if pos < stageIndex {
				if end, repeated := repeatEnd[pos]; repeated && stageIndex <= end {
					active = true
				} else {
					done++
				}
			} else if pos == stageIndex {
				active = true
			}
		}
		for _, id := range item.Tasks {
			total++
			finished, started := true, false
			for pos, task := range r.Tasks {
				if task != id {
					continue
				}
				if pos >= taskIndex {
					finished = false
				}
				if pos <= taskIndex {
					started = true
				}
			}
			if finished {
				done++
			}
			active = active || (started && !finished)
		}
		switch {
		case completed || (total > 0 && done == total):
			row.Status = "completed"
		case active || done > 0 || total == 0:
			// An item without references spans the whole routine, so it is
			// current from the first tick until the run completes.
			row.Status = "in_progress"
		}
		out = append(out, row)
	}
	return out
}
