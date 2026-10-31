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
