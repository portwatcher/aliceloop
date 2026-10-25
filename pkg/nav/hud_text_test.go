package nav

import (
	"image"
	"math"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

func TestHUDTextUsesOnlyOneExactCurrentBlockAtEverySize(t *testing.T) {
	for _, scale := range []float64{.75, 1, 1.25} {
		bounds := image.Rect(17, 23, 17+int(640*scale), 23+int(360*scale))
		box := bridge.TextBlock{Text: " Guide ", X: 17 + int(100*scale), Y: 23 + int(80*scale), W: int(80 * scale), H: int(20 * scale)}
		f := Frame{Image: image.NewRGBA(bounds), Blocks: map[string][]bridge.TextBlock{"screen": {
			{Text: "Guide journal", X: 18, Y: 24, W: 90, H: 20},
			{Text: "guide", X: 18, Y: 24, W: 90, H: 20}, box,
		}}}
		g, found, err := (HUDMarker{Marker: "screen", MarkerText: "Guide"}).Locate(f, nil)
		bearing, pitch := ScreenAngles(140*scale, 90*scale, bounds.Dx(), bounds.Dy(), 90)
		if err != nil || !found || !g.BearingKnown || g.DistanceKnown || g.ID != "Guide" || math.Abs(g.Bearing-bearing) > 1e-9 || math.Abs(g.Pitch-pitch) > 1e-9 {
			t.Fatalf("scale=%v goal=%+v found=%v err=%v", scale, g, found, err)
		}
	}
}

func TestHUDTextRejectsMissingDuplicateAndInvalidCurrentBounds(t *testing.T) {
	for _, mode := range []string{"missing", "duplicate", "zero", "outside", "overflow", "nil image", "internal whitespace"} {
		f := Frame{Image: image.NewRGBA(image.Rect(0, 0, 640, 360)), Readings: map[string]string{"distance": "1"}, Blocks: map[string][]bridge.TextBlock{"screen": {{Text: "Guide", X: 10, Y: 20, W: 50, H: 20}}}}
		switch mode {
		case "missing":
			f.Blocks["screen"][0].Text = "Guide journal"
		case "duplicate":
			f.Blocks["screen"] = append(f.Blocks["screen"], f.Blocks["screen"][0])
		case "zero":
			f.Blocks["screen"][0].W = 0
		case "outside":
			f.Blocks["screen"][0].X = 620
		case "overflow":
			f.Blocks["screen"][0].W = int(^uint(0) >> 1)
		case "nil image":
			f.Image = nil
		case "internal whitespace":
			f.Blocks["screen"][0].Text = "Gui de"
		}
		g, found, err := (HUDMarker{Marker: "screen", MarkerText: "Guide", Distance: "distance"}).Locate(f, nil)
		if err == nil || found || g.BearingKnown || g.DistanceKnown {
			t.Fatalf("%s produced target despite invalid text: %+v %v %v", mode, g, found, err)
		}
	}
}
