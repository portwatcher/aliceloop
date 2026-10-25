package nav

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestMapHeadingDisplacementIgnoresVisualAngles(t *testing.T) {
	for _, angle := range []string{"0", "120", "240"} {
		frame := Frame{Readings: map[string]string{"player": "match 0.99 at 95,45 rot " + angle},
			Blocks: map[string][]bridge.TextBlock{"player": {{X: 95, Y: 45, W: 10, H: 10}}}}
		fix, ok, err := (MapMarker{ROI: "player", Heading: recipe.MapHeadingDisplacement}).Locate(frame)
		if err != nil || !ok || fix.Position != (recipe.Point{X: 100, Y: 50}) || fix.HeadingKnown {
			t.Fatalf("rotation %s contaminated displacement fix: %+v %t %v", angle, fix, ok, err)
		}
	}
}

func TestMapHeadingTemplatePreservesConePriority(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for x := 51; x < 60; x++ {
		img.Set(x, 50, color.RGBA{90, 200, 255, 255})
	}
	f := Frame{Image: img, Readings: map[string]string{"player": "match 0.99 at 45,45 rot 0"},
		Blocks: map[string][]bridge.TextBlock{"player": {{X: 45, Y: 45, W: 10, H: 10}}}}
	for _, mode := range []string{"", recipe.MapHeadingTemplate} {
		loc := MapMarker{ROI: "player", Heading: mode}
		fix, ok, err := loc.Locate(f)
		if err != nil || !ok || !fix.HeadingKnown || fix.Heading != -90 {
			t.Fatalf("legacy rotation changed: %+v %v", fix, err)
		}
		loc.Cone = &recipe.ViewCone{Color: "#5ac8ff", Tolerance: .01, Radius: 10, Inner: 1}
		fix, ok, err = loc.Locate(f)
		if err != nil || !ok || !fix.HeadingKnown || math.Abs(fix.Heading) > .01 {
			t.Fatalf("cone did not override rotation: %+v %v", fix, err)
		}
	}
}
