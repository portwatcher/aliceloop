package recipe

import (
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func headingRecipe() Recipe {
	return Recipe{
		Perception: Perception{ROIs: map[string]ROI{
			"player": {Type: "template", Rotations: 12},
			"map":    {Type: "ocr_text"},
			"arrow":  {Type: "template", Rotations: 4},
		}},
		Navigation: Navigation{Localizer: LocalizerMapMarker, Map: &MapView{
			Open: []Step{{Action: "key_tap", Key: "M"}}, Opened: Condition{ROI: "map", Contains: "Map"},
			Close: []Step{{Action: "key_tap", Key: "ESC"}}, Player: "player",
		}},
	}
}

func TestMapHeadingPolicyValidation(t *testing.T) {
	for _, mode := range []string{"", MapHeadingTemplate, MapHeadingDisplacement} {
		r := headingRecipe()
		r.Navigation.Map.Heading = mode
		if err := r.validateNavigation(); err != nil {
			t.Fatalf("%q rejected with rotated position marker: %v", mode, err)
		}
	}
	for _, tc := range []struct {
		name   string
		mutate func(*Recipe)
		want   string
	}{
		{"unknown", func(r *Recipe) { r.Navigation.Map.Heading = "unknown" }, "must be template or displacement"},
		{"cone", func(r *Recipe) { r.Navigation.Map.Cone = &ViewCone{Color: "#5ac8ff", Radius: 26} }, "cannot be combined"},
		{"heading ROI", func(r *Recipe) { r.Navigation.HeadingROI = "arrow" }, "cannot be combined"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := headingRecipe()
			r.Navigation.Map.Heading = MapHeadingDisplacement
			tc.mutate(&r)
			if err := r.validateNavigation(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("unexpected validation: %v", err)
			}
		})
	}
	for _, mode := range []string{"", MapHeadingTemplate} {
		r := headingRecipe()
		r.Navigation.Map.Heading = mode
		r.Navigation.Map.Cone = &ViewCone{Color: "#5ac8ff", Radius: 26}
		r.Navigation.HeadingROI = "arrow"
		if err := r.validateNavigation(); err != nil {
			t.Fatalf("legacy visual heading combination rejected: %v", err)
		}
	}
}

func TestMapHeadingPolicySerialization(t *testing.T) {
	var m MapView
	if err := yaml.Unmarshal([]byte("player: player\nheading: displacement\n"), &m); err != nil || m.Heading != MapHeadingDisplacement {
		t.Fatalf("YAML policy lost: %+v %v", m, err)
	}
	data, err := json.Marshal(m)
	if err != nil || !strings.Contains(string(data), `"heading":"displacement"`) {
		t.Fatalf("JSON policy lost: %s %v", data, err)
	}
}
