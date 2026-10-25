package recipe

import (
	"strings"
	"testing"
)

func occlusionRecipe() Recipe {
	r := headingRecipe()
	r.Perception.ROIs["target"] = ROI{Type: "template"}
	r.Perception.ROIs["prompt"] = ROI{Type: "screen_text"}
	r.Navigation.Map.TargetOcclusion = &MapTargetOcclusion{}
	r.Stages = []Stage{{ID: "walk", Navigate: &NavigateGoal{Target: TargetMapPOI, POI: "target"}, Until: &Condition{ROI: "prompt", Contains: "Interact"}}}
	return r
}

func TestTargetOcclusionRequiresObservedCompletionAndBoundedLifetime(t *testing.T) {
	r := occlusionRecipe()
	if err := r.validateMapTargetOcclusion(); err != nil {
		t.Fatal(err)
	}
	if p := r.Navigation.Map.TargetOcclusion.Effective(); p.MaxFixes != 3 || p.MaxAgeMS != 30000 {
		t.Fatalf("unbounded defaults: %+v", p)
	}
	for _, tc := range []struct {
		name string
		edit func(*Recipe)
		want string
	}{
		{"fix limit", func(r *Recipe) { r.Navigation.Map.TargetOcclusion.MaxFixes = 9 }, "max_fixes"},
		{"age limit", func(r *Recipe) { r.Navigation.Map.TargetOcclusion.MaxAgeMS = 60001 }, "max_age_ms"},
		{"negative limit", func(r *Recipe) { r.Navigation.Map.TargetOcclusion.MaxFixes = -1 }, "max_fixes"},
		{"arrival only", func(r *Recipe) { r.Stages[0].Until = nil }, "observed world"},
		{"map completion", func(r *Recipe) { r.Stages[0].Until = &Condition{ROI: "target", NotEmpty: true} }, "world observations"},
		{"rotated target", func(r *Recipe) { r.Perception.ROIs["target"] = ROI{Type: "template", Rotations: 12} }, "non-rotated"},
		{"text target", func(r *Recipe) { r.Stages[0].Navigate.Text = "Target" }, "non-rotated"},
		{"action only", func(r *Recipe) { r.Stages[0].Until = &Condition{LastAction: "move_forward_probe"} }, "world observation"},
		{"synthetic only", func(r *Recipe) { r.Stages[0].Until = &Condition{ROI: StuckReading, NotEmpty: true} }, "world observation"},
		{"missing OCR", func(r *Recipe) { r.Stages[0].Until = &Condition{ROI: "prompt", Empty: true} }, "world observation"},
		{"negative only", func(r *Recipe) { r.Stages[0].Until = &Condition{ROI: "prompt", NotContains: "Wait"} }, "world observation"},
		{"whitespace equals", func(r *Recipe) { r.Stages[0].Until = &Condition{ROI: "prompt", Equals: " \t "} }, "world observation"},
		{"unobserved alternative", func(r *Recipe) {
			r.Stages[0].Until = &Condition{Any: []Condition{{ROI: "prompt", Contains: "Interact"}, {LastAction: "move_forward_probe"}}}
		}, "world observation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := occlusionRecipe()
			tc.edit(&r)
			if err := r.validateMapTargetOcclusion(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid policy accepted: %v", err)
			}
		})
	}
}

func TestTargetOcclusionAllowsWorldGuardAcrossBooleanPaths(t *testing.T) {
	for _, c := range []Condition{
		{All: []Condition{{ROI: "prompt", Contains: "Interact"}, {LastAction: "move_forward_probe"}}},
		{Any: []Condition{{ROI: "prompt", Contains: "Interact"}, {ROI: "prompt", Contains: "Ready"}}},
		{ROI: "prompt", NotEmpty: true, Any: []Condition{{LastAction: "move_forward_probe"}, {LastAction: "turn_left"}}},
	} {
		r := occlusionRecipe()
		r.Stages[0].Until = &c
		if err := r.validateMapTargetOcclusion(); err != nil {
			t.Fatal(err)
		}
	}
}
