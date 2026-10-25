package nav

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestMapMarkerHeadingSources(t *testing.T) {
	marker := []bridge.TextBlock{{Text: "player", X: 95, Y: 45, W: 10, H: 10}}
	// A rotated template reading: 90° clockwise from up is east, heading 0.
	fix, ok, err := MapMarker{ROI: "player"}.Locate(Frame{Readings: map[string]string{"player": "match 0.970 at 95,45 rot 90"}, Blocks: map[string][]bridge.TextBlock{"player": marker}})
	if err != nil || !ok || fix.Position != (recipe.Point{X: 100, Y: 50}) || !fix.HeadingKnown || fix.Heading != 0 || fix.Absolute {
		t.Fatalf("rotated marker fix %+v %v %v", fix, ok, err)
	}
	// A view cone drawn toward the lower left (135° in map pixels).
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	for r := 8; r <= 24; r++ {
		for a := 115.0; a <= 155; a++ {
			s, c := math.Sincos(a * math.Pi / 180)
			img.Set(100+int(float64(r)*c), 50+int(float64(r)*s), color.RGBA{90, 200, 255, 255})
		}
	}
	cone := &recipe.ViewCone{Color: "#5ac8ff", Tolerance: .05, Radius: 14}
	fix, ok, err = MapMarker{ROI: "player", Cone: cone, Scale: 2}.Locate(Frame{Image: img, Readings: map[string]string{"player": "match 0.95 at 95,45"}, Blocks: map[string][]bridge.TextBlock{"player": marker}})
	if err != nil || !ok || !fix.HeadingKnown || math.Abs(fix.Heading-135) > 3 {
		t.Fatalf("cone heading %+v %v %v", fix, ok, err)
	}
	// Neither: the heading comes from a forward probe later.
	fix, ok, _ = MapMarker{ROI: "player"}.Locate(Frame{Blocks: map[string][]bridge.TextBlock{"player": marker}})
	if !ok || fix.HeadingKnown {
		t.Fatalf("heading invented without cone or rotation: %+v", fix)
	}
	if _, ok, _ := (MapMarker{ROI: "player"}).Locate(Frame{}); ok {
		t.Fatal("marker found on an empty frame")
	}
	if h, ok := HeadingFromRotation("match 0.9 at 1,1 rot 180"); !ok || h != 90 {
		t.Fatalf("minimap arrow pointing down reads %v", h)
	}
}

func TestMapPOIAndRelativeFix(t *testing.T) {
	blocks := map[string][]bridge.TextBlock{
		"player": {{Text: "player", X: 290, Y: 170, W: 20, H: 20}},
		"bench":  {{Text: "bench", X: 440, Y: 90, W: 20, H: 20}},
		"labels": {{Text: "蒙德城", X: 10, Y: 10, W: 60, H: 20, Confidence: .9}, {Text: "冒险家协会", X: 400, Y: 300, W: 80, H: 20, Confidence: .8}, {Text: "冒险家协会 委托", X: 100, Y: 300, W: 80, H: 20, Confidence: .99}},
	}
	f := Frame{Blocks: blocks}
	fix, goal, err := LocateMap(MapMarker{ROI: "player"}, MapPOI{ROI: "bench"}, f)
	if err != nil || fix.Position != (recipe.Point{X: -150, Y: 80}) || goal.Position != (recipe.Point{}) || goal.ID != "bench" {
		t.Fatalf("relative fix %+v goal %+v err %v", fix, goal, err)
	}
	// The same scene panned by the map: the relative fix is unchanged.
	panned := map[string][]bridge.TextBlock{"player": {{X: 250, Y: 200, W: 20, H: 20}}, "bench": {{X: 400, Y: 120, W: 20, H: 20}}}
	again, _, _ := LocateMap(MapMarker{ROI: "player"}, MapPOI{ROI: "bench"}, Frame{Blocks: panned})
	if again.Position != fix.Position {
		t.Fatalf("map pan moved the fix: %+v vs %+v", again.Position, fix.Position)
	}
	g, ok, _ := MapPOI{ROI: "labels", Text: "冒险家协会"}.Locate(f, nil)
	if !ok || g.Position != (recipe.Point{X: 440, Y: 310}) {
		t.Fatalf("label POI picked %+v", g)
	}
	if _, _, err := LocateMap(MapMarker{ROI: "player"}, MapPOI{ROI: "labels", Text: "凯瑟琳"}, f); err == nil {
		t.Fatal("missing POI located")
	}
}

func TestHUDMarkerAngles(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	h := HUDMarker{Marker: "marker", Distance: "distance", FOVDeg: 90}
	at := func(x, y int, distance string) Goal {
		g, _, err := h.Locate(Frame{Image: img, Readings: map[string]string{"distance": distance}, Blocks: map[string][]bridge.TextBlock{"marker": {{X: x - 4, Y: y - 4, W: 8, H: 8}}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	g := at(640, 180, "1,234 m")
	if !g.BearingKnown || math.Abs(g.Bearing-45) > .5 || math.Abs(g.Pitch) > .5 || !g.Clamped {
		t.Fatalf("right edge %+v", g)
	}
	if g.Distance != 1234 || !g.DistanceKnown {
		t.Fatalf("thousands separator: %v", g.Distance)
	}
	if d, _ := ReadoutDistance("1.5 km"); d != 1500 {
		t.Fatalf("kilometers: %v", d)
	}
	g = at(320, 20, "250m")
	if math.Abs(g.Bearing) > .5 || g.Pitch < 20 || g.Clamped || g.Distance != 250 {
		t.Fatalf("above center %+v", g)
	}
	g, ok, _ := h.Locate(Frame{Image: img, Readings: map[string]string{"distance": "90 m"}}, nil)
	if !ok || g.BearingKnown || g.Distance != 90 {
		t.Fatalf("hidden marker with a readout %+v", g)
	}
	b, p := ScreenAngles(320, 180, 640, 360, 0)
	if b != 0 || p != 0 {
		t.Fatalf("center angles %v %v", b, p)
	}
}

func TestBestLabelPrefersExactText(t *testing.T) {
	blocks := []bridge.TextBlock{{Text: "圣遗物推荐", X: 1, W: 1, H: 1, Confidence: .99}, {Text: "圣遗物", X: 2, W: 1, H: 1, Confidence: .7}, {Text: "传送", X: 3, W: 0, H: 1}}
	if b, ok := BestLabel(blocks, "圣遗物"); !ok || b.X != 2 {
		t.Fatalf("picked %+v", b)
	}
	if b, ok := BestLabel(blocks, "推荐"); !ok || b.X != 1 {
		t.Fatalf("containment %+v", b)
	}
	if _, ok := BestLabel(blocks, "传送"); ok {
		t.Fatal("empty box tapped")
	}
}
