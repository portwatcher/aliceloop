package harness

import (
	"testing"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// The minimap circle is a frame-space value: the square around it must be
// measured on a live frame (or assumed) like any roi.
func TestMinimapCircleIsAFrameSpaceValue(t *testing.T) {
	spec := node.MinimapSpec{Center: [2]int{540, 110}, Radius: 60, Arrow: 12, Frame: "world", Scale: 1.5}
	n := recipe.Node{Name: "Walk", Recognition: recipe.Recognition{Type: recipe.DirectHit}, Action: recipe.Action{Type: node.Navigate,
		Navigate: &node.NavigateParams{Localizer: node.LocalizerSpec{Kind: node.LocalizerMinimap, Minimap: &spec}}}}
	vs := frameValues(n, nil)
	if len(vs) != 1 || vs[0].Field != "Walk/action.navigate.localizer.minimap" || vs[0].kind != "rect" || vs[0].key != "480,50,120,120" {
		t.Fatalf("frame values %+v", vs)
	}
	m := newMeasurements()
	if m.measured(vs[0]) != "" {
		t.Fatal("measured before any call")
	}
	remember(m.Rects, rectKey([4]int{480, 50, 120, 120}), "crop_template img-0001")
	if m.measured(vs[0]) == "" {
		t.Fatal("a crop of the square does not measure it")
	}
	if !needsConfirmation(&recipe.Recipe{}, n) {
		t.Fatal("a minimap leg carries frame-space data")
	}
}

// A minimap anchor adds its template and its box's corner (the circle's
// centre minus the offset), measured by the anchor's crop or a
// template_match hit of it that starts there.
func TestMinimapAnchorIsFrameSpace(t *testing.T) {
	spec := node.MinimapSpec{Center: [2]int{540, 110}, Radius: 60, Arrow: 12, Frame: "world", Scale: 1.5,
		Anchor: &node.MinimapAnchor{Template: "minimap_frame.png", Offset: [2]int{140, 90}}}
	n := recipe.Node{Name: "Walk", Recognition: recipe.Recognition{Type: recipe.DirectHit}, Action: recipe.Action{Type: node.Navigate,
		Navigate: &node.NavigateParams{Localizer: node.LocalizerSpec{Kind: node.LocalizerMinimap, Minimap: &spec}}}}
	vs := frameValues(n, map[string]string{"minimap_frame.png": "d1"})
	if len(vs) != 3 || vs[1].Field != "Walk/action.navigate.localizer.minimap.anchor" || vs[1].key != "400,20" || vs[2].kind != "template" {
		t.Fatalf("frame values %+v", vs)
	}
	m := newMeasurements()
	remember(m.Rects, "400,2,30,30", "call-0001")
	remember(m.Rects, "40,20,30,30", "call-0002")
	if m.measured(vs[1]) != "" {
		t.Fatal("a box starting elsewhere measured the corner")
	}
	remember(m.Rects, "400,20,30,30", "call-0003")
	if m.measured(vs[1]) != "call-0003" {
		t.Fatal("the anchor's crop does not measure its corner")
	}
	m.Templates["minimap_frame.png"], m.TemplateDigests["minimap_frame.png"] = "call-0003", "d1"
	if m.measured(vs[2]) != "call-0003" {
		t.Fatal("the cropped template is not measured")
	}
}
