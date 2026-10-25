package recipe

import "testing"

func numericValidationRecipe() Recipe {
	r := repeatValidationRecipe()
	r.Stages[2].Repeat = nil
	r.Stages[0].Snapshot = []string{"remaining", "cost", "count"}
	r.Perception.ROIs["cost"] = ROI{Type: "ocr_number", Rect: [4]float64{0, 0, 1, 1}, Stages: []string{"start"}}
	r.Perception.ROIs["count"] = r.Perception.ROIs["cost"]
	r.Stages[3].VerifyDelta = []NumericDelta{{Snapshot: "start", ROI: "remaining", Equals: NumericChange{AmountROI: "cost", FactorROI: "count", Sign: -1}}}
	return r
}

func TestNumericStageValidation(t *testing.T) {
	r := numericValidationRecipe()
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*Recipe)
	}{
		{"unknown source", func(r *Recipe) { r.Stages[3].VerifyDelta[0].Snapshot = "absent" }},
		{"future source", func(r *Recipe) { r.Stages[0].VerifyDelta = r.Stages[3].VerifyDelta }},
		{"missing baseline", func(r *Recipe) { r.Stages[0].Snapshot = []string{"cost", "count"} }},
		{"missing factor", func(r *Recipe) { r.Stages[0].Snapshot = []string{"remaining", "cost"} }},
		{"duplicate", func(r *Recipe) { r.Stages[0].Snapshot = []string{"remaining", "remaining"} }},
		{"not numeric", func(r *Recipe) {
			roi := r.Perception.ROIs["cost"]
			roi.Type = "ocr_text"
			r.Perception.ROIs["cost"] = roi
		}},
		{"inactive source", func(r *Recipe) {
			roi := r.Perception.ROIs["cost"]
			roi.Stages = []string{"work"}
			r.Perception.ROIs["cost"] = roi
		}},
		{"inactive current", func(r *Recipe) {
			roi := r.Perception.ROIs["remaining"]
			roi.Stages = []string{"start", "work", "check"}
			r.Perception.ROIs["remaining"] = roi
		}},
		{"unobserved until", func(r *Recipe) { r.Stages[3].Until = nil }},
		{"complete bypass", func(r *Recipe) { r.Choices[0].Complete = true; r.Choices[0].Stage = "after" }},
		{"ambiguous expected", func(r *Recipe) { value := "1"; r.Stages[3].VerifyDelta[0].Equals.Value = &value }},
		{"bad sign", func(r *Recipe) { r.Stages[3].VerifyDelta[0].Equals.Sign = 2 }},
		{"unbounded checks", func(r *Recipe) {
			for len(r.Stages[3].VerifyDelta) <= 16 {
				r.Stages[3].VerifyDelta = append(r.Stages[3].VerifyDelta, r.Stages[3].VerifyDelta[0])
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := numericValidationRecipe()
			tc.change(&r)
			if err := r.Validate(); err == nil {
				t.Fatal("invalid numeric stage accepted")
			}
		})
	}
}
