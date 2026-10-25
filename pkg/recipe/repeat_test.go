package recipe

import (
	"strings"
	"testing"
)

func repeatValidationRecipe() Recipe {
	one := 1.0
	r := Recipe{Version: "1.0", Name: "observed_repetition", Target: Target{Driver: "sim"},
		Perception: Perception{ROIs: map[string]ROI{"remaining": {Type: "ocr_number", Rect: [4]float64{0, 0, 1, 1}}}},
		Choices:    []Choice{{ID: "work", Steps: []Step{{Action: "wait", DurationMS: 1}}}}}
	for _, id := range []string{"start", "work", "check", "after"} {
		r.Stages = append(r.Stages, Stage{ID: id, Until: &Condition{ROI: "remaining", NotEmpty: true}})
	}
	r.Stages[2].Repeat = &StageRepeat{From: "start", While: Condition{ROI: "remaining", Min: &one}, MaxIterations: 3}
	r.Defaults()
	return r
}

func TestStageRepeatValidationRejectsUnsafeControlFlow(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Recipe)
	}{
		{"missing bound", func(r *Recipe) { r.Stages[2].Repeat.MaxIterations = 0 }},
		{"excessive bound", func(r *Recipe) { r.Stages[2].Repeat.MaxIterations = 101 }},
		{"self jump", func(r *Recipe) { r.Stages[2].Repeat.From = "check" }},
		{"forward jump", func(r *Recipe) { r.Stages[2].Repeat.From = "after" }},
		{"unknown jump", func(r *Recipe) { r.Stages[2].Repeat.From = "missing" }},
		{"unobserved end", func(r *Recipe) { r.Stages[2].Until = nil }},
		{"overlapping", func(r *Recipe) {
			r.Stages[3].Repeat = &StageRepeat{From: "work", While: r.Stages[2].Repeat.While, MaxIterations: 2}
		}},
		{"nested", func(r *Recipe) {
			r.Stages[3].Repeat = &StageRepeat{From: "start", While: r.Stages[2].Repeat.While, MaxIterations: 2}
		}},
		{"history", func(r *Recipe) { r.Stages[2].Repeat.While = Condition{LastAction: "work"} }},
		{"synthetic", func(r *Recipe) { r.Stages[2].Repeat.While = Condition{ROI: StuckReading, NotEmpty: true} }},
		{"missing is exit", func(r *Recipe) { r.Stages[2].Repeat.While = Condition{ROI: "remaining", Empty: true} }},
		{"text numeric", func(r *Recipe) {
			x := r.Perception.ROIs["remaining"]
			x.Type = "ocr_text"
			r.Perception.ROIs["remaining"] = x
		}},
		{"inactive read", func(r *Recipe) {
			x := r.Perception.ROIs["remaining"]
			x.Stages = []string{"after"}
			r.Perception.ROIs["remaining"] = x
		}},
		{"complete bypass", func(r *Recipe) { r.Stages = r.Stages[:3]; r.Choices[0].Complete, r.Choices[0].Stage = true, "check" }},
		{"global complete", func(r *Recipe) { r.Choices[0].Complete = true }},
		{"middle complete", func(r *Recipe) { r.Choices[0].Complete, r.Choices[0].Stage = true, "work" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := repeatValidationRecipe()
			tc.change(&r)
			if err := r.Validate(); err == nil {
				t.Fatal("unsafe repeat accepted")
			}
		})
	}
	r := repeatValidationRecipe()
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int{1, 100} {
		r.Stages[2].Repeat.MaxIterations = limit
		if err := r.Validate(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStageRepeatFalseIsDifferentFromUnknown(t *testing.T) {
	r := repeatValidationRecipe()
	p := r.Stages[2].Repeat
	for _, text := range []string{"", " ", "3/5", "x3", "NaN", "1e2", "１２", strings.Repeat("9", 129)} {
		if value, err := p.Evaluate(map[string]string{"remaining": text}, r.Perception.ROIs); err == nil || value {
			t.Fatalf("invalid numeric value %q chose a branch: %v %v", text, value, err)
		}
	}
	for _, tc := range []struct {
		text string
		want bool
	}{{"0", false}, {"1", true}, {"2", true}, {" 2 ", true}} {
		if value, err := p.Evaluate(map[string]string{"remaining": tc.text}, r.Perception.ROIs); err != nil || value != tc.want {
			t.Fatalf("value %q: %v %v", tc.text, value, err)
		}
	}
	// An OR branch cannot hide another required observation that is absent.
	p.While = Condition{Any: []Condition{{ROI: "remaining", NotEmpty: true}, {ROI: "second", NotEmpty: true}}}
	r.Perception.ROIs["second"] = ROI{Type: "ocr_number"}
	if _, err := p.Evaluate(map[string]string{"remaining": "1"}, r.Perception.ROIs); err == nil {
		t.Fatal("missing OR input accepted")
	}
	p.While = Condition{Compare: &NumericCompare{LeftROI: "remaining", RightROI: "second", Op: "ne"}}
	if _, err := p.Evaluate(map[string]string{"remaining": "1", "second": "bad"}, r.Perception.ROIs); err == nil {
		t.Fatal("invalid compare operand accepted")
	}
}

func TestStageRepeatNumericBoundaryIsExact(t *testing.T) {
	r := repeatValidationRecipe()
	v := .1
	p := StageRepeat{While: Condition{ROI: "remaining", Min: &v}}
	for _, tc := range []struct {
		text string
		want bool
	}{{"0.1", true}, {"0.099999999999999999999999999", false}} {
		if got, err := p.Evaluate(map[string]string{"remaining": tc.text}, r.Perception.ROIs); err != nil || got != tc.want {
			t.Fatalf("%s: %v %v", tc.text, got, err)
		}
	}
}

func TestStageRepeatPlanRemainsOpenUntilGroupExit(t *testing.T) {
	r := repeatValidationRecipe()
	for _, index := range []int{1, 2, 0} {
		rows := r.TrackPlan(index, 0, false)
		for i := 0; i < 3; i++ {
			if rows[i].Status == "completed" {
				t.Fatalf("group declared done at stage %d: %+v", index, rows)
			}
		}
	}
	rows := r.TrackPlan(3, 0, false)
	for i := 0; i < 3; i++ {
		if rows[i].Status != "completed" {
			t.Fatalf("exited group unfinished: %+v", rows)
		}
	}
}
