package recipe

import "testing"

func plannedRecipe() *Recipe {
	r := &Recipe{Version: "1.0", Name: "planned", Target: Target{Driver: "sim"}, Perception: Perception{ROIs: map[string]ROI{"status": {Rect: [4]float64{0, 0, 1, 1}, Type: "ocr_text"}}}}
	for _, id := range []string{"bench", "craft", "domain"} {
		stage := Stage{ID: id}
		if id != "domain" {
			stage.Until = &Condition{ROI: "status", Contains: id}
		}
		r.Stages = append(r.Stages, stage)
		r.Choices = append(r.Choices, Choice{ID: id + "_act", Stage: id, Complete: id == "domain", Steps: []Step{{Action: "key_tap", Key: "F"}}})
	}
	r.Plan = []PlanItem{
		{ID: "resin", Title: "合成浓缩树脂", Stages: []string{"bench", "craft"}, Evidence: "材料读数变化"},
		{ID: "farm", Title: "刷圣遗物", Stages: []string{"domain"}},
	}
	r.Defaults()
	return r
}

func TestPlanValidation(t *testing.T) {
	if err := plannedRecipe().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Recipe){
		"unknown stage": func(r *Recipe) { r.Plan[0].Stages = []string{"missing"} },
		"duplicate id":  func(r *Recipe) { r.Plan[1].ID = "resin" },
		"empty title":   func(r *Recipe) { r.Plan[0].Title = "" },
		"task ref":      func(r *Recipe) { r.Plan[0].Tasks = []string{"bench_act"} },
	} {
		r := plannedRecipe()
		mutate(r)
		if r.Validate() == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	parsed, err := Parse([]byte(`version: "1.0"
name: tasks
target: {driver: sim}
perception: {rois: {}}
tasks: [open, claim, open]
plan:
  - {id: all, title: Claim everything, tasks: [open, claim]}
  - {id: later, title: Claim only, tasks: [claim]}
choices:
  - {id: open, description: Open the menu, steps: [{action: key_tap, key: M}]}
  - {id: claim, description: Claim, steps: [{action: key_tap, key: F}]}
`))
	if err != nil {
		t.Fatal(err)
	}
	// The first ordered task is current from the start; a later task waits.
	if plan := parsed.TrackPlan(0, 0, false); plan[0].Status != "in_progress" || plan[1].Status != "pending" {
		t.Fatalf("initial tasks: %+v", plan)
	}
	if plan := parsed.TrackPlan(0, 1, false); plan[0].Status != "in_progress" || plan[1].Status != "in_progress" {
		t.Fatalf("partially completed repeated task: %+v", plan)
	}
	if plan := parsed.TrackPlan(0, 2, false); plan[0].Status != "in_progress" || plan[1].Status != "completed" {
		t.Fatalf("repeated task still pending: %+v", plan)
	}
	if plan := parsed.TrackPlan(0, 3, false); plan[0].Status != "completed" {
		t.Fatalf("finished tasks: %+v", plan)
	}
}

func TestEffectivePlanDerivation(t *testing.T) {
	r := plannedRecipe()
	r.Plan = nil
	plan := r.EffectivePlan()
	if len(plan) != 3 || plan[0].ID != "bench" || plan[2].Stages[0] != "domain" {
		t.Fatalf("stage derivation: %+v", plan)
	}
	tasks := &Recipe{Name: "t", Tasks: []string{"open", "claim", "open"}, Choices: []Choice{{ID: "open", Description: "Open the menu"}, {ID: "claim"}}}
	plan = tasks.EffectivePlan()
	if len(plan) != 2 || plan[0].Title != "Open the menu" || plan[1].Title != "claim" {
		t.Fatalf("task derivation: %+v", plan)
	}
	goal := &Recipe{Name: "patrol", Description: "Collect targets"}
	if plan = goal.EffectivePlan(); len(plan) != 1 || plan[0].Title != "Collect targets" {
		t.Fatalf("goal derivation: %+v", plan)
	}
	if status := goal.TrackPlan(0, 0, false); status[0].Status != "in_progress" {
		t.Fatalf("goal in progress: %+v", status)
	}
	if status := goal.TrackPlan(0, 0, true); status[0].Status != "completed" {
		t.Fatalf("goal completed: %+v", status)
	}
}

func TestTrackPlanFollowsStages(t *testing.T) {
	r := plannedRecipe()
	want := [][2]string{{"in_progress", "pending"}, {"in_progress", "pending"}, {"completed", "in_progress"}, {"completed", "completed"}}
	for stageIndex, statuses := range want {
		plan := r.TrackPlan(stageIndex, 0, false)
		if plan[0].Status != statuses[0] || plan[1].Status != statuses[1] || plan[0].Evidence != "材料读数变化" {
			t.Fatalf("stage %d: %+v", stageIndex, plan)
		}
	}
	if plan := r.TrackPlan(1, 0, true); plan[1].Status != "completed" {
		t.Fatalf("completed run: %+v", plan)
	}
}
