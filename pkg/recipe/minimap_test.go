package recipe

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/node"
)

// minimapRecipe is the menu chain plus a minimap leg over a route drawn in
// the frame of a 64x48 world map.
func minimapRecipe(t *testing.T, dir string, routeFrame string) (Recipe, *node.MinimapSpec) {
	t.Helper()
	write := func(path string, data []byte) Attachment {
		full := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return Attachment{Path: path, SHA256: Hash(data)}
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewNRGBA(image.Rect(0, 0, 64, 48))); err != nil {
		t.Fatal(err)
	}
	world := write("map/world.png", pngData.Bytes())
	world.ID, world.Kind = "world_map", KindWorldMap
	frameJSON, _ := json.Marshal(node.MapFrame{ID: "world", Image: "world_map", Units: "game", OriginX: 32, OriginY: 24, Scale: 2, YAxis: "up"})
	frame := write("map/world.json", frameJSON)
	frame.ID, frame.Kind = "world", KindMapFrame
	routeJSON, _ := json.Marshal(node.Route{ID: "r", Frame: routeFrame, Waypoints: []node.RouteWaypoint{{ID: "a", X: 1, Y: 2}}})
	route := write("routes/r.json", routeJSON)
	route.ID, route.Kind = "r", KindRoute

	spec := &node.MinimapSpec{Center: [2]int{540, 110}, Radius: 60, Arrow: 12, Frame: "world", Scale: 1.5,
		Heading: &node.Reading{Name: "facing", Node: "Read.Facing", Kind: node.KindNumber}}
	b := MenuChain()
	b.ClientSize = []int{640, 360}
	b.Attachments = []Attachment{world, frame, route}
	b.Nodes = append(b.Nodes,
		Node{Name: "Walk", Recognition: Recognition{Type: DirectHit}, Action: Action{Type: node.Navigate, Navigate: &node.NavigateParams{
			Localizer: node.LocalizerSpec{Kind: node.LocalizerMinimap, Minimap: spec},
			Target:    node.TargetSpec{Kind: node.TargetRouteWaypoint, Route: "r"}, ArrivalRadius: 2, MaxSteps: 10, TimeoutMS: 1000}}},
		Node{Name: "Read.Facing", Recognition: Recognition{Type: node.Heading, Heading: &node.HeadingParams{ROI: [4]int{528, 98, 25, 25}, Lower: [3]int{0, 200, 220}, Upper: [3]int{60, 255, 255}}}, Action: Action{Type: DoNothing}})
	return b, spec
}

func TestMinimapLegLoadsItsFrameAndWorldMap(t *testing.T) {
	dir := t.TempDir()
	b, _ := minimapRecipe(t, dir, "world")
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
	l, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if f, err := l.MapFrame("world"); err != nil || f.Image != "world_map" {
		t.Fatalf("frame %+v %v", f, err)
	}
	m, err := l.WorldMap("world_map")
	if err != nil || m.Bounds() != image.Rect(0, 0, 64, 48) {
		t.Fatalf("world map %v %v", m, err)
	}
	if _, ok := m.(*image.RGBA); !ok {
		t.Fatalf("world map decoded as %T, want RGBA for draw's fast path", m)
	}
	if again, _ := l.WorldMap("world_map"); again != m {
		t.Fatal("the world map was decoded twice")
	}
	if _, err := l.WorldMap("world"); err == nil {
		t.Fatal("a map frame served as a world map")
	}

	l2, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "map", "world.png"), []byte("not the map"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := l2.WorldMap("world_map"); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("a changed world map: %v", err)
	}
}

// A world map larger than MaxWorldMapSide is refused from its header,
// before anything is decoded.
func TestWorldMapRefusesAContinent(t *testing.T) {
	dir := t.TempDir()
	b, _ := minimapRecipe(t, dir, "world")
	ihdr := make([]byte, 17)
	copy(ihdr, "IHDR")
	binary.BigEndian.PutUint32(ihdr[4:], 45056)
	binary.BigEndian.PutUint32(ihdr[8:], 38912)
	ihdr[12], ihdr[13] = 8, 6 // 8-bit RGBA
	var huge bytes.Buffer
	huge.Write([]byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}) // the PNG signature
	_ = binary.Write(&huge, binary.BigEndian, uint32(13))
	huge.Write(ihdr)
	_ = binary.Write(&huge, binary.BigEndian, crc32.ChecksumIEEE(ihdr))
	if err := os.WriteFile(filepath.Join(dir, "map", "world.png"), huge.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	b.Attachments[0].SHA256 = Hash(huge.Bytes())
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
	l, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.WorldMap("world_map"); err == nil || !strings.Contains(err.Error(), "45056x38912") {
		t.Fatalf("a continent-sized map: %v", err)
	}
}

func TestMinimapLegValidatesItsReferences(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*Recipe, *node.MinimapSpec)
		want string
	}{
		"frame is a route":       {func(_ *Recipe, s *node.MinimapSpec) { s.Frame = "r" }, "not a map_frame"},
		"undefined heading node": {func(_ *Recipe, s *node.MinimapSpec) { s.Heading.Node = "Read.Nowhere" }, "undefined node"},
		"circle off the client":  {func(_ *Recipe, s *node.MinimapSpec) { s.Center = [2]int{600, 110} }, "outside the 640x360"},
		"reserved map_marker": {func(b *Recipe, _ *node.MinimapSpec) {
			b.Nodes[len(b.Nodes)-2].Action.Navigate.Localizer = node.LocalizerSpec{Kind: node.LocalizerMapMarker}
		}, "not implemented"},
	} {
		b, spec := minimapRecipe(t, t.TempDir(), "world")
		tc.edit(&b, spec)
		if err := b.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	b, _ := minimapRecipe(t, t.TempDir(), "world")
	b.ClientSize = nil
	if err := b.Validate(); err != nil {
		t.Fatalf("without a client size the circle is unchecked: %v", err)
	}
}

func TestMinimapLegNeedsItsRouteInTheFrame(t *testing.T) {
	dir := t.TempDir()
	b, _ := minimapRecipe(t, dir, "")
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "minimap localizes in \"world\"") {
		t.Fatalf("a route outside the frame: %v", err)
	}
}

// A minimap anchor names an image attachment: a crop under image/.
func TestMinimapAnchorNamesAnImageAttachment(t *testing.T) {
	dir := t.TempDir()
	b, spec := minimapRecipe(t, dir, "world")
	spec.Anchor = &node.MinimapAnchor{Template: "minimap_frame.png", Offset: [2]int{40, 30}}
	if err := b.Validate(); err == nil || !strings.Contains(err.Error(), "anchor") {
		t.Fatalf("an anchor without its template: %v", err)
	}
	b.Attachments = append(b.Attachments, Attachment{ID: "image.minimap_frame", Kind: KindImage, Path: "image/minimap_frame.png", SHA256: strings.Repeat("a", 64)})
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
}
