package recipe

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestTemplateSamplingSchemaIsExplicitAndRejectsUnsupportedModes(t *testing.T) {
	for _, mode := range []string{"", "half_pixel"} {
		r := matchRecipe()
		roi := r.Perception.ROIs["icons"]
		roi.Sampling = mode
		r.Perception.ROIs["icons"] = roi
		if err := r.Validate(); err != nil {
			t.Fatalf("mode %q: %v", mode, err)
		}
		data, err := yaml.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := Parse(data)
		if err != nil || parsed.Perception.ROIs["icons"].Sampling != mode {
			t.Fatalf("sampling did not survive parse: %v %v", parsed, err)
		}
	}
	for _, tc := range []struct {
		mode, typ string
		rotations int
	}{
		{"integer", "template", 0}, {"quarter_pixel", "template", 0}, {" half_pixel", "template", 0},
		{"half_pixel", "screen_text", 0}, {"half_pixel", "template", 4}, {"half_pixel", "template", 72},
	} {
		r := matchRecipe()
		roi := r.Perception.ROIs["icons"]
		roi.Sampling, roi.Type, roi.Rotations = tc.mode, tc.typ, tc.rotations
		roi.MaxMatches = 1
		r.Perception.ROIs["icons"] = roi
		if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "sampling") {
			t.Fatalf("accepted %+v: %v", tc, err)
		}
	}
}

func TestTargetOcclusionRejectsFractionalPlayerGeometryButAllowsTarget(t *testing.T) {
	r := occlusionRecipe()
	target := r.Perception.ROIs["target"]
	target.Sampling = "half_pixel"
	r.Perception.ROIs["target"] = target
	if err := r.validateMapTargetOcclusion(); err != nil {
		t.Fatal(err)
	}
	player := r.Perception.ROIs[r.Navigation.Map.Player]
	player.Sampling = "half_pixel"
	r.Perception.ROIs[r.Navigation.Map.Player] = player
	if err := r.validateMapTargetOcclusion(); err == nil || !strings.Contains(err.Error(), "player's alpha geometry") {
		t.Fatalf("fractional player support accepted: %v", err)
	}
}
