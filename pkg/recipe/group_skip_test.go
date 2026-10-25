package recipe

import (
	"strings"
	"testing"
)

func TestGroupSkipStrictPositiveEvidence(t *testing.T) {
	rois := map[string]ROI{"stock": {Type: "ocr_number"}, "cost": {Type: "ocr_number"}, "screen": {Type: "screen_text"}}
	c := Condition{All: []Condition{{ROI: "screen", Contains: "Ready"}, {Compare: &NumericCompare{LeftROI: "stock", RightROI: "cost", Op: "lt"}}}}
	p := StageRepeat{SkipWhen: &c}
	for _, tc := range []struct {
		stock, cost, screen string
		want, invalid       bool
	}{
		{"0", "2", "Ready", true, false}, {"2", "2", "Ready", false, false}, {"3", "2", "Ready", false, false},
		{"", "2", "Ready", false, true}, {"3/4", "2", "Ready", false, true}, {"1", "?", "Ready", false, true}, {"1", "2", "", false, true},
		{"9007199254740992", "9007199254740993", "Ready", true, false},
	} {
		got, err := p.EvaluateSkip(map[string]string{"stock": tc.stock, "cost": tc.cost, "screen": tc.screen}, rois)
		if got != tc.want || (err != nil) != tc.invalid {
			t.Fatalf("%+v got=%t err=%v", tc, got, err)
		}
	}
	for _, c := range []Condition{{ROI: "screen", Empty: true}, {ROI: "screen", NotContains: "Ready"}, {ROI: "screen", Equals: " "}, {ROI: "screen", Contains: " "}, {LastAction: "done"}, {ROI: StuckReading, NotEmpty: true}, {Any: []Condition{{ROI: "screen", Contains: "Ready"}, {ROI: "screen", Empty: true}}}} {
		if err := validateSkipCondition(c, rois); err == nil {
			t.Fatalf("unsafe skip accepted: %+v", c)
		}
	}
	if _, err := p.EvaluateSkip(map[string]string{"stock": "1", "cost": "2", "screen": strings.Repeat("x", 65537)}, rois); err == nil {
		t.Fatal("unbounded proof accepted")
	}
}

func TestGroupSkipValidationRequiresEntryObservationsAndContainedNumericHistory(t *testing.T) {
	r := repeatValidationRecipe()
	r.Stages[2].Repeat.SkipWhen = &Condition{ROI: "remaining", Equals: "0"}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"inactive", "absence", "outside-snapshot", "many-readings"} {
		t.Run(mode, func(t *testing.T) {
			r := repeatValidationRecipe()
			r.Stages[2].Repeat.SkipWhen = &Condition{ROI: "remaining", Equals: "0"}
			switch mode {
			case "inactive":
				roi := r.Perception.ROIs["remaining"]
				roi.Stages = []string{"check"}
				r.Perception.ROIs["remaining"] = roi
			case "absence":
				r.Stages[2].Repeat.SkipWhen = &Condition{ROI: "remaining", Empty: true}
			case "outside-snapshot":
				r.Stages[0].Snapshot = []string{"remaining"}
				value := "0"
				r.Stages[3].VerifyDelta = []NumericDelta{{Snapshot: "start", ROI: "remaining", Equals: NumericChange{Value: &value}}}
			case "many-readings":
				c := Condition{}
				for i := 0; i < 17; i++ {
					name := strings.Repeat("n", i+1)
					r.Perception.ROIs[name] = r.Perception.ROIs["remaining"]
					c.All = append(c.All, Condition{ROI: name, NotEmpty: true})
				}
				r.Stages[2].Repeat.SkipWhen = &c
			}
			if err := r.Validate(); err == nil {
				t.Fatalf("unsafe %s accepted", mode)
			}
		})
	}
}
