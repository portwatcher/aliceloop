package recipe

import (
	"math"
	"testing"
)

func TestRejectInvalidPerceptionFilters(t *testing.T) {
	for _, roi := range []ROI{
		{Type: "ocr_text", MinIncrease: .1},
		{Type: "color", MinIncrease: math.NaN()},
		{Type: "color", MinIncrease: 1.1},
		{Type: "ocr_text", TextPattern: "["},
		{Type: "color", TextPattern: `\d+`},
		{Type: "color", AnchorText: "label"},
		{Type: "ocr_text", AnchorTolerance: -1},
	} {
		r, err := Load("../../examples/zzz_daily.alice.yaml")
		if err != nil {
			t.Fatal(err)
		}
		roi.Rect = [4]float64{0, 0, 1, 1}
		r.Perception.ROIs["invalid"] = roi
		if r.Validate() == nil {
			t.Fatalf("invalid filter accepted: %+v", roi)
		}
	}
	for _, cooldown := range []int{-1, 60001} {
		r, err := Load("../../examples/zzz_daily.alice.yaml")
		if err != nil {
			t.Fatal(err)
		}
		r.Choices[0].CooldownMS = cooldown
		if r.Validate() == nil {
			t.Fatalf("invalid cooldown accepted: %d", cooldown)
		}
	}
}
