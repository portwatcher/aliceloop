package recipe

import "testing"

func matchRecipe() *Recipe {
	r := &Recipe{Version: "1.0", Name: "detected_target", Target: Target{Driver: "sim", ScreenWidth: 400, ScreenHeight: 200},
		Perception: Perception{ROIs: map[string]ROI{
			"icons":  {Rect: [4]float64{0, 0, 1, 1}, Type: "template", Template: "icons.png", MaxMatches: 16},
			"anchor": {Rect: [4]float64{0, 0, 1, 1}, Type: "template", Template: "anchor.png"},
			"labels": {Rect: [4]float64{0, 0, 1, 1}, Type: "screen_text"},
		}},
		Choices: []Choice{{ID: "select", Steps: []Step{{Action: "tap_match", ROI: "icons", NearestTo: "anchor"}}}}, Tasks: []string{"select"},
	}
	r.Defaults()
	return r
}

func TestDetectedMatchSchema(t *testing.T) {
	if err := matchRecipe().Validate(); err != nil {
		t.Fatal(err)
	}
	text := matchRecipe()
	text.Choices[0].Steps[0].NearestTo = "labels"
	text.Choices[0].Steps[0].AnchorText = "Destination"
	if err := text.Validate(); err != nil {
		t.Fatal(err)
	}
	tests := map[string]func(*Recipe){
		"unknown target":          func(r *Recipe) { r.Choices[0].Steps[0].ROI = "missing" },
		"text target":             func(r *Recipe) { r.Choices[0].Steps[0].ROI = "labels" },
		"unknown anchor":          func(r *Recipe) { r.Choices[0].Steps[0].NearestTo = "missing" },
		"same anchor":             func(r *Recipe) { r.Choices[0].Steps[0].NearestTo = "icons" },
		"unlabeled text anchor":   func(r *Recipe) { r.Choices[0].Steps[0].NearestTo = "labels" },
		"template anchor label":   func(r *Recipe) { r.Choices[0].Steps[0].AnchorText = "Destination" },
		"negative gap":            func(r *Recipe) { r.Choices[0].Steps[0].DistanceGap = -.1 },
		"unrelated action fields": func(r *Recipe) { r.Choices[0].Steps[0].Action = "wait" },
		"replay":                  func(r *Recipe) { r.Choices[0].Steps[0].Repeat = 2 },
		"coordinate":              func(r *Recipe) { r.Choices[0].Steps[0].X = 30 },
		"too many matches": func(r *Recipe) {
			roi := r.Perception.ROIs["icons"]
			roi.MaxMatches = 65
			r.Perception.ROIs["icons"] = roi
		},
		"rotated multiple": func(r *Recipe) {
			roi := r.Perception.ROIs["icons"]
			roi.Rotations = 36
			r.Perception.ROIs["icons"] = roi
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			r := matchRecipe()
			mutate(r)
			if err := r.Validate(); err == nil {
				t.Fatal("accepted invalid detected target")
			}
		})
	}
}
