package recipe

import "testing"

func TestUICircleSelectorValidation(t *testing.T) {
	base := UISelector{Shape: "circle", Below: "Rewards", Above: "Balance", Order: "leftmost", ExpectedCount: 4, IndexROI: "claimed"}
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*UISelector){
		func(s *UISelector) { s.ExpectedCount = 0 },
		func(s *UISelector) { s.ExpectedCount = 1 },
		func(s *UISelector) { s.ExpectedCount = 33 },
		func(s *UISelector) { s.Below = "" },
		func(s *UISelector) { s.Above = "" },
		func(s *UISelector) { s.Order = "topmost" },
		func(s *UISelector) { s.AnchorPattern = "4" },
		func(s *UISelector) { s.Adjacent = "left" },
		func(s *UISelector) { s.IndexROI = " " },
	} {
		s := base
		edit(&s)
		if err := s.Validate(); err == nil {
			t.Fatalf("accepted %+v", s)
		}
	}
	stage := Stage{ID: "claim", UI: &UIGoal{Goal: "Claim next reward", Selector: &base}, Until: &Condition{ROI: "screen", Contains: "Done"}}
	r := Recipe{Perception: Perception{ROIs: map[string]ROI{"screen": {Type: "screen_text", Rect: [4]float64{0, 0, 1, 1}}, "claimed": {Type: "ocr_number", Stages: []string{"claim"}}}}}
	if err := r.validateUI(stage); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"missing", "text", "inactive"} {
		t.Run(mode, func(t *testing.T) {
			roi := ROI{Type: "ocr_number"}
			switch mode {
			case "missing":
				delete(r.Perception.ROIs, "claimed")
			case "text":
				roi.Type = "screen_text"
				r.Perception.ROIs["claimed"] = roi
			case "inactive":
				roi.Stages = []string{"other"}
				r.Perception.ROIs["claimed"] = roi
			}
			if err := r.validateUI(stage); err == nil {
				t.Fatal("accepted unusable index ROI")
			}
		})
	}
	base.IndexROI = ""
	if err := r.validateUI(stage); err != nil {
		t.Fatal(err)
	}
	square := UISelector{Shape: "square", AnchorPattern: "4", Adjacent: "left", ExpectedCount: 4}
	if err := square.Validate(); err == nil {
		t.Fatal("square silently ignored expected_count")
	}
	square.ExpectedCount, square.IndexROI = 0, "claimed"
	if err := square.Validate(); err == nil {
		t.Fatal("square silently ignored index_roi")
	}
}
