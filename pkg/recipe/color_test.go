package recipe

import (
	"math"
	"testing"
)

func TestColorMeasurementSchema(t *testing.T) {
	min := .12
	rank := func() *ColorRank {
		return &ColorRank{Parts: 4, Axis: "vertical", Order: "min", MinGap: .08, ReferenceMin: &min}
	}
	for _, roi := range []ROI{
		{Type: "color_fraction", Color: "#ffffff"},
		{Type: "color_fraction", Color: "#ffffff", ColorAxis: "horizontal", MinCoverage: .2},
		{Type: "color_rank", Color: "#ffffff", Rank: rank()},
	} {
		r, err := Load("../../examples/zzz_daily.alice.yaml")
		if err != nil {
			t.Fatal(err)
		}
		roi.Rect = [4]float64{0, 0, 1, 1}
		r.Perception.ROIs["measure"] = roi
		if err := r.Validate(); err != nil {
			t.Fatalf("valid measurement %+v: %v", roi, err)
		}
	}
	badRank := rank()
	badRank.ReferenceMin = nil
	for _, roi := range []ROI{
		{Type: "color_fraction", Threshold: .1},
		{Type: "color_fraction", MinCoverage: .2},
		{Type: "color_fraction", ColorAxis: "diagonal"},
		{Type: "color_fraction", ColorAxis: "horizontal", MinCoverage: math.NaN()},
		{Type: "color_fraction", Rank: rank()},
		{Type: "color", ColorAxis: "vertical"},
		{Type: "color_rank"},
		{Type: "color_rank", Rank: badRank},
		{Type: "color_rank", Rank: &ColorRank{Parts: 1, Axis: "vertical", Order: "min", MinGap: .1, ReferenceMin: &min}},
		{Type: "color_rank", Rank: &ColorRank{Parts: 4, Axis: "vertical", Order: "min", ReferenceMin: &min}},
	} {
		if err := roi.validateColorMeasure(); err == nil {
			t.Fatalf("invalid measurement accepted: %+v", roi)
		}
	}
}
