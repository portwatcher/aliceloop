package nav

import (
	"image"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

func TestHUDMarkerRejectsMultipleCurrentTargets(t *testing.T) {
	f := Frame{Image: image.NewRGBA(image.Rect(0, 0, 640, 360)), Readings: map[string]string{"distance": "1"}, Blocks: map[string][]bridge.TextBlock{"signal": {{X: 10, Y: 20, W: 5, H: 5}, {X: 600, Y: 20, W: 5, H: 5}}}}
	g, found, err := (HUDMarker{Marker: "signal", Distance: "distance"}).Locate(f, nil)
	if err == nil || found || g.BearingKnown || g.DistanceKnown {
		t.Fatalf("ambiguous target selected: %+v %v %v", g, found, err)
	}
}
