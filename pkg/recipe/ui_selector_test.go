package recipe

import "testing"

func TestUISelectorValidation(t *testing.T) {
	base := UISelector{AnchorPattern: `^[×x]?\s*4$`, Below: "Recommendations", Above: "Attributes", Order: "topmost", Adjacent: "left", Shape: "square"}
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*UISelector){func(s *UISelector) { s.AnchorPattern = "[" }, func(s *UISelector) { s.AnchorPattern = "" }, func(s *UISelector) { s.Order = "random" }, func(s *UISelector) { s.Adjacent = "offset" }, func(s *UISelector) { s.Shape = "template" }, func(s *UISelector) { s.Below = " " }} {
		s := base
		edit(&s)
		if s.Validate() == nil {
			t.Fatalf("accepted %+v", s)
		}
	}
	r := Recipe{Perception: Perception{ROIs: map[string]ROI{"screen": {Rect: [4]float64{0, 0, 1, 1}, Type: "screen_text"}}}}
	stage := Stage{UI: &UIGoal{Goal: "Open matching control", Selector: &base}, Until: &Condition{ROI: "screen", Contains: "Done"}}
	if err := r.validateUI(stage); err != nil {
		t.Fatal(err)
	}
	stage.UI.Path = []string{"Conflicting label"}
	if err := r.validateUI(stage); err == nil {
		t.Fatal("accepted competing selector and path")
	}
	stage.UI.Path = nil
	r.Perception.ROIs["screen"] = ROI{Rect: [4]float64{0, .1, 1, .8}, Type: "screen_text"}
	if err := r.validateUI(stage); err == nil {
		t.Fatal("accepted page-specific selector ROI")
	}
}
