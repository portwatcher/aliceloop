package recipe

import (
	"strings"
	"testing"
)

func relationRecipe(t *testing.T) *Recipe {
	t.Helper()
	r, err := Parse([]byte(branchRecipeYAML))
	if err != nil {
		t.Fatal(err)
	}
	r.Choices[0].Steps[0].Cases[0].Steps[0].TextRelation = &TextRelation{Below: "Materials"}
	return r
}

func TestTextRelationValidatesNestedFullFrameScreenText(t *testing.T) {
	if err := relationRecipe(t).Validate(); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*Recipe, *Step){
		"empty anchor": func(_ *Recipe, s *Step) { s.TextRelation.Below = " \n" },
		"long anchor":  func(_ *Recipe, s *Step) { s.TextRelation.Below = strings.Repeat("字", 65) },
		"missing ROI":  func(_ *Recipe, s *Step) { s.ROI = "" },
		"unknown ROI":  func(_ *Recipe, s *Step) { s.ROI = "absent" },
		"numeric ROI": func(r *Recipe, _ *Step) {
			roi := r.Perception.ROIs["screen"]
			roi.Type = "ocr_number"
			r.Perception.ROIs["screen"] = roi
		},
		"cropped ROI": func(r *Recipe, _ *Step) {
			roi := r.Perception.ROIs["screen"]
			roi.Rect = [4]float64{0, .5, 1, .5}
			r.Perception.ROIs["screen"] = roi
		},
		"different action": func(_ *Recipe, s *Step) { s.Action, s.Require = "wait", nil },
	} {
		t.Run(name, func(t *testing.T) {
			r := relationRecipe(t)
			edit(r, &r.Choices[0].Steps[0].Cases[0].Steps[0])
			if err := r.Validate(); err == nil {
				t.Fatal("accepted invalid relation")
			}
		})
	}
	step := relationRecipe(t).Choices[0].Steps[0].Cases[0].Steps[0]
	step.TextRelation.Below = strings.Repeat("字", 64)
	if err := step.Validate(); err != nil {
		t.Fatal("64 Unicode characters should be accepted", err)
	}
}

func TestTextRelationParseRejectsUnknownDirections(t *testing.T) {
	source := strings.Replace(branchRecipeYAML, "text: Confirm", "text: Confirm\n                text_relation: {below: Materials}", 1)
	if _, err := Parse([]byte(source)); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse([]byte(strings.Replace(source, "below: Materials", "nearest: Materials", 1))); err == nil {
		t.Fatal("unknown selector was ignored")
	}
}
