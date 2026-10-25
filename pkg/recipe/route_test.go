package recipe

import (
	"path/filepath"
	"strings"
	"testing"
)

func routedRecipe() *Recipe {
	r := &Recipe{Version: "1.0", Name: "routed", Target: Target{Driver: "sim"}, Perception: Perception{ROIs: map[string]ROI{
		"prompt": {Rect: [4]float64{0, 0, 1, .1}, Type: "ocr_text"},
		"world":  {Rect: [4]float64{0, .1, 1, .8}, Type: "motion"},
	}}}
	r.Navigation.MotionROI = "world"
	r.Routes = map[string]Route{"to_bench": {
		Steps:           []Step{{Action: "key_down", Key: "W", Timing: "exact"}, {Action: "wait", DurationMS: 1200, Timing: "exact"}, {Action: "key_up", Key: "W", Timing: "exact"}},
		Accept:          &Condition{ROI: "prompt", Contains: "合成"},
		AcceptTimeoutMS: 3000,
	}}
	r.Escalation = &Escalation{StageTimeoutMS: 120000, NoChangeRepeats: 3, UnknownScreenMS: 10000, Anomalies: []Anomaly{{ID: "captcha", When: Condition{ROI: "prompt", Contains: "验证"}, NeedsUser: true}}}
	r.Choices = []Choice{
		{ID: "walk", Description: "replay the recorded route", Moves: true, Steps: []Step{{Action: "replay", Route: "to_bench"}}},
		{ID: "jump", Description: "clear an obstacle", Reflex: true, When: &Condition{ROI: StuckReading, NotEmpty: true}, Steps: []Step{{Action: "key_tap", Key: "SPACE"}}},
		{ID: "craft", Description: "interact", Complete: true, When: &Condition{ROI: "prompt", Contains: "合成"}, Steps: []Step{{Action: "key_tap", Key: "F"}}},
	}
	r.Defaults()
	return r
}

func TestRoutesMotionAndEscalationValidate(t *testing.T) {
	if err := routedRecipe().Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*Recipe){
		"route without accept":      func(r *Recipe) { rt := r.Routes["to_bench"]; rt.Accept = nil; r.Routes["to_bench"] = rt },
		"route without timeout":     func(r *Recipe) { rt := r.Routes["to_bench"]; rt.AcceptTimeoutMS = 0; r.Routes["to_bench"] = rt },
		"route with file and steps": func(r *Recipe) { rt := r.Routes["to_bench"]; rt.File = "x.json"; r.Routes["to_bench"] = rt },
		"route with neither":        func(r *Recipe) { rt := r.Routes["to_bench"]; rt.Steps = nil; r.Routes["to_bench"] = rt },
		"nested replay": func(r *Recipe) {
			rt := r.Routes["to_bench"]
			rt.Steps = []Step{{Action: "replay", Route: "to_bench"}}
			r.Routes["to_bench"] = rt
		},
		"route wait_until": func(r *Recipe) {
			rt := r.Routes["to_bench"]
			rt.Steps = []Step{{Action: "wait_until", Until: &Condition{ROI: "prompt", NotEmpty: true}, TimeoutMS: 10}}
			r.Routes["to_bench"] = rt
		},
		"route motion_roi not motion":   func(r *Recipe) { rt := r.Routes["to_bench"]; rt.MotionROI = "prompt"; r.Routes["to_bench"] = rt },
		"replay unknown route":          func(r *Recipe) { r.Choices[0].Steps[0].Route = "missing" },
		"route field without replay":    func(r *Recipe) { r.Choices[1].Steps[0].Route = "to_bench" },
		"replay with extra fields":      func(r *Recipe) { r.Choices[0].Steps[0].Key = "W" },
		"motion_roi not motion":         func(r *Recipe) { r.Navigation.MotionROI = "prompt" },
		"motion threshold out of range": func(r *Recipe) { r.Navigation.MotionStuckThreshold = 2 },
		"motion roi with threshold": func(r *Recipe) {
			roi := r.Perception.ROIs["world"]
			roi.Threshold = .5
			r.Perception.ROIs["world"] = roi
		},
		"anomaly unknown roi": func(r *Recipe) { r.Escalation.Anomalies[0].When.ROI = "missing" },
		"duplicate anomaly":   func(r *Recipe) { r.Escalation.Anomalies = append(r.Escalation.Anomalies, r.Escalation.Anomalies[0]) },
		"escalation bounds":   func(r *Recipe) { r.Escalation.MaxPerStage = 101 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := routedRecipe()
			mutate(r)
			if r.Validate() == nil {
				t.Fatal("invalid recipe accepted")
			}
		})
	}
}

func TestEscalationDefaults(t *testing.T) {
	legacy := (*Escalation)(nil).Effective()
	if legacy.MaxTotal != 3 || legacy.MaxPerStage != 3 || legacy.RouteFailures != 2 || legacy.StageTimeoutMS != 0 {
		t.Fatalf("legacy defaults changed: %+v", legacy)
	}
	configured := (&Escalation{StageTimeoutMS: 5000}).Effective()
	if configured.MaxTotal != 3 || configured.MaxPerStage != 2 || configured.StageTimeoutMS != 5000 {
		t.Fatalf("configured defaults: %+v", configured)
	}
}

func TestRouteFileRoundTripAndResolve(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bench.route.json")
	steps := []Step{{Action: "key_down", Key: "W", Timing: "exact"}, {Action: "mouse_move_rel", DX: 40, DurationMS: 60, Timing: "exact"}, {Action: "key_up", Key: "W", Timing: "exact"}}
	if err := SaveRouteFile(path, NewRouteFile("bench", "mondstadt gate", "human", steps)); err != nil {
		t.Fatal(err)
	}
	f, err := LoadRouteFile(path)
	if err != nil || f.Source != "human" || len(f.Steps) != 3 || f.RecordedAt == "" {
		t.Fatalf("round trip: %+v %v", f, err)
	}
	if err := SaveRouteFile(filepath.Join(dir, "bad.json"), RouteFile{Version: RouteFileVersion, Name: "bad", Steps: []Step{{Action: "replay", Route: "x"}}}); err == nil {
		t.Fatal("nested replay saved")
	}
	r := routedRecipe()
	r.Routes["to_bench"] = Route{File: "bench.route.json", Accept: &Condition{ROI: "prompt", Contains: "合成"}, AcceptTimeoutMS: 3000}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	resolved, err := ResolveRoutes(r, dir)
	if err != nil || len(resolved["to_bench"].Steps) != 3 || resolved["to_bench"].Accept == nil {
		t.Fatalf("resolve: %+v %v", resolved, err)
	}
	if _, err := ResolveRoutes(r, t.TempDir()); err == nil || !strings.Contains(err.Error(), "to_bench") {
		t.Fatalf("missing file accepted: %v", err)
	}
}

func TestStuckReadingIsReservedForConditions(t *testing.T) {
	if err := (Condition{ROI: StuckReading, NotEmpty: true}).Validate(map[string]ROI{}); err != nil {
		t.Fatal(err)
	}
	if err := (Condition{ROI: "other", NotEmpty: true}).Validate(map[string]ROI{}); err == nil {
		t.Fatal("unknown ROI accepted")
	}
	if !(Condition{ROI: StuckReading, NotEmpty: true}).Match(map[string]string{StuckReading: "stuck"}, "") {
		t.Fatal("stuck reading did not match")
	}
}
