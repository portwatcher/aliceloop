package recipe

import (
	"strings"
	"testing"
)

func TestUIRequireValidation(t *testing.T) {
	for _, mode := range []string{"valid", "empty", "history", "negative only", "missing", "inactive", "historical ROI", "unguarded fallback", "guarded choice", "path fallback unused"} {
		t.Run(mode, func(t *testing.T) {
			r := focusValidationRecipe()
			g := r.Stages[0].UI
			g.Require = &Condition{ROI: "screen", Contains: "Menu"}
			switch mode {
			case "empty":
				g.Require.Empty, g.Require.Contains = true, ""
			case "history":
				g.Require.LastAction = "old"
			case "negative only":
				g.Require.NotContains, g.Require.Contains = "Purchase", ""
			case "missing":
				g.Require.ROI = "missing"
			case "inactive":
				r.Stages = append(r.Stages, Stage{ID: "other", UI: &UIGoal{Goal: "Finish"}, Until: &Condition{ROI: "screen", Contains: "Done"}})
				r.Perception.ROIs["count"] = ROI{Type: "ocr_number", Rect: [4]float64{0, 0, .1, .1}, Stages: []string{"other"}}
				g.Require = &Condition{ROI: "count", Equals: "1"}
			case "historical ROI":
				r.Perception.ROIs["changed"] = ROI{Type: "color", Rect: [4]float64{0, 0, .1, .1}, Color: "#ffffff", MinIncrease: .1}
				g.Require = &Condition{ROI: "changed", NotEmpty: true}
			case "unguarded fallback", "guarded choice", "path fallback unused":
				g.Focus = nil
				r.Choices = []Choice{{ID: "fallback", Steps: []Step{{Action: "key_tap", Key: "F"}}}}
				if mode == "guarded choice" {
					r.Choices[0].When = &Condition{ROI: "screen", Contains: "Separate page"}
				}
				if mode == "path fallback unused" {
					g.Path = []string{"Next"}
				}
			}
			err := r.Validate()
			valid := mode == "valid" || mode == "guarded choice" || mode == "path fallback unused"
			if (err == nil) != valid {
				t.Fatalf("valid=%v err=%v", valid, err)
			}
			if err != nil && !strings.Contains(err.Error(), "ui.require") {
				t.Fatalf("wrong validation boundary: %v", err)
			}
		})
	}
}
