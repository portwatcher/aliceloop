package recipe

import (
	"strings"
	"testing"
)

func textNavigationRecipe() Recipe {
	r := Recipe{Version: "1.0", Name: "text_navigation", Target: Target{Driver: "sim"}, Perception: Perception{ROIs: map[string]ROI{
		"screen":   {Type: "screen_text", Rect: [4]float64{0, 0, 1, 1}},
		"distance": {Type: "ocr_number", Rect: [4]float64{0, 0, .1, .1}},
	}}, Navigation: Navigation{HUDMarker: &HUDMarker{Marker: "screen", MarkerText: "Guide"}},
		Stages: []Stage{{ID: "approach", Navigate: &NavigateGoal{Target: TargetHUDMarker}, Until: &Condition{ROI: "screen", Contains: "Interact"}}}}
	r.Defaults()
	return r
}

func TestHUDTextNavigationValidation(t *testing.T) {
	r := textNavigationRecipe()
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"missing text", "long text", "cropped screen", "ordinary OCR", "wrong type", "inactive", "without until even with distance"} {
		r := textNavigationRecipe()
		roi := r.Perception.ROIs["screen"]
		switch mode {
		case "missing text":
			r.Navigation.HUDMarker.MarkerText = " "
		case "long text":
			r.Navigation.HUDMarker.MarkerText = strings.Repeat("名", 65)
		case "cropped screen":
			roi.Rect = [4]float64{.1, .1, .5, .5}
		case "ordinary OCR":
			roi.Type = "ocr_text"
		case "wrong type":
			roi.Type = "color"
			roi.Color = "#ffffff"
		case "inactive":
			roi.Stages = []string{"later"}
			r.Stages = append(r.Stages, Stage{ID: "later", Until: &Condition{ROI: "distance", NotEmpty: true}})
		case "without until even with distance":
			r.Navigation.HUDMarker.Distance = "distance"
			r.Stages[0].Until = nil
		}
		r.Perception.ROIs["screen"] = roi
		if err := r.Validate(); err == nil {
			t.Fatalf("accepted %s", mode)
		}
	}
}

func TestHUDTextArrivalNeedsEvidenceBeyondLabel(t *testing.T) {
	for _, c := range []Condition{
		{ROI: "screen", Contains: "Guide"},
		{ROI: "screen", Equals: "guide"},
		{ROI: "screen", NotEmpty: true},
		{ROI: "screen", Matches: "Gui.*"},
		{ROI: "screen", Contains: "Guide", LastAction: "move_forward_probe"},
		{Any: []Condition{{ROI: "screen", Contains: "Interact"}, {ROI: "screen", Contains: "Guide"}}},
		{LastAction: "move_forward_probe"},
		{ROI: "screen", Empty: true},
		{ROI: "screen", NotContains: "missing"},
	} {
		r := textNavigationRecipe()
		r.Stages[0].Until = &c
		if err := r.Validate(); err == nil {
			t.Fatalf("accepted unsupported arrival: %+v", c)
		}
	}
}

func TestHUDTextStageOverrideDoesNotBorrowGlobalDistance(t *testing.T) {
	r := textNavigationRecipe()
	r.Perception.ROIs["beacon"] = ROI{Type: "color", Rect: [4]float64{0, 0, 1, 1}, Color: "#ff00ff"}
	r.Navigation.HUDMarker = &HUDMarker{Marker: "beacon", Distance: "distance", FOVDeg: 75}
	r.Stages[0].Navigate.POI, r.Stages[0].Navigate.Text = "screen", "Guide"
	r.Stages = append(r.Stages, Stage{ID: "beacon", Navigate: &NavigateGoal{Target: TargetHUDMarker}})
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	text, icon := r.EffectiveHUDMarker(r.Stages[0].Navigate), r.EffectiveHUDMarker(r.Stages[1].Navigate)
	if text.Marker != "screen" || text.MarkerText != "Guide" || text.Distance != "" || text.FOVDeg != 75 || icon.Marker != "beacon" || icon.Distance != "distance" || icon.MarkerText != "" {
		t.Fatalf("cross-stage target contamination: text=%+v icon=%+v", text, icon)
	}
	text.Marker = "mutated"
	if r.Navigation.HUDMarker.Marker != "beacon" {
		t.Fatal("effective marker mutated global defaults")
	}
	r.Stages = r.Stages[:1]
	r.Stages[0].Until = nil
	if r.Validate() == nil {
		t.Fatal("override borrowed global distance for unobserved arrival")
	}
	r.Stages[0].Until = &Condition{ROI: "screen", Contains: "Interact"}
	r.Navigation.HUDMarker = nil
	if err := r.Validate(); err != nil {
		t.Fatal("self-contained stage override should work without global marker:", err)
	}
	r.Stages[0].Navigate.POI = ""
	if r.Validate() == nil {
		t.Fatal("text override without ROI accepted")
	}
}
