package nav

import (
	"image"
	"math"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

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
