package recipe

import (
	"strings"
	"testing"
)

func focusValidationRecipe() Recipe {
	r := Recipe{Version: "1.0", Name: "focus", Target: Target{Driver: "sim"},
		Perception: Perception{ROIs: map[string]ROI{"screen": {Type: "screen_text", Rect: [4]float64{0, 0, 1, 1}}}},
		Stages:     []Stage{{ID: "open", UI: &UIGoal{Goal: "Open materials", Focus: &UIFocus{KeyHint: "F", Target: "Craft", ScrollDY: 1, MaxSteps: 6}}, Until: &Condition{ROI: "screen", Contains: "Materials"}}}}
	r.Defaults()
	return r
}

func TestUIFocusValidation(t *testing.T) {
	r := focusValidationRecipe()
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"lower key", "chord", "no target", "long target", "multi wheel", "zero wheel", "unbounded", "zero limit", "path", "selector", "cropped", "reserved", "label completion", "padded label completion", "history completion", "negative completion", "any label completion", "no completion"} {
		r := focusValidationRecipe()
		g := r.Stages[0].UI
		switch mode {
		case "lower key":
			g.Focus.KeyHint = "f"
		case "chord":
			g.Focus.KeyHint = "CTRL+F"
		case "no target":
			g.Focus.Target = " "
		case "long target":
			g.Focus.Target = strings.Repeat("字", 65)
		case "multi wheel":
			g.Focus.ScrollDY = 2
		case "zero wheel":
			g.Focus.ScrollDY = 0
		case "unbounded":
			g.Focus.MaxSteps = 33
		case "zero limit":
			g.Focus.MaxSteps = 0
		case "path":
			g.Path = []string{"Craft"}
		case "selector":
			g.Selector = &UISelector{AnchorPattern: "Craft", Adjacent: "left", Shape: "square"}
		case "cropped":
			roi := r.Perception.ROIs["screen"]
			roi.Rect = [4]float64{0, 0, .5, .5}
			r.Perception.ROIs["screen"] = roi
		case "reserved":
			r.Perception.ROIs[UIFocusReading] = ROI{Type: "ocr_text", Rect: [4]float64{0, 0, 1, 1}}
		case "label completion":
			r.Stages[0].Until.Contains = "Craft"
		case "padded label completion":
			g.Focus.Target = " Craft "
			r.Stages[0].Until = &Condition{ROI: "screen", Equals: "Craft"}
		case "history completion":
			r.Stages[0].Until = &Condition{ROI: "screen", Contains: "Craft", LastAction: "opened"}
		case "negative completion":
			r.Stages[0].Until = &Condition{ROI: "screen", Empty: true}
		case "any label completion":
			r.Stages[0].Until = &Condition{Any: []Condition{{ROI: "screen", Contains: "Materials"}, {ROI: "screen", Contains: "Craft"}}}
		case "no completion":
			r.Stages[0].Until = nil
		}
		if err := r.Validate(); err == nil {
			t.Errorf("accepted %s", mode)
		}
	}
}
