package ocr

import (
	"context"
	"image"
	"image/draw"
	_ "image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
	xdraw "golang.org/x/image/draw"
)

// Saved native frames are local evidence, not assets or source fixtures.
func TestColorComponentSavedFrames(t *testing.T) {
	root := os.Getenv("ALICELOOP_COMPONENT_FIXTURES")
	if root == "" {
		t.Skip("set ALICELOOP_COMPONENT_FIXTURES to saved overnight frames")
	}
	spec := recipe.ColorComponent{Hue: [2]float64{330, 350}, MinSaturation: .7, MinValue: .7, MinArea: .0002, MaxArea: .02}
	for _, tc := range []struct {
		path     string
		positive bool
	}{
		{"stage-d-enter-confirmed-live-01/000009-finished.png", true},
		{"stage-a-selector-live-01/000032-finished.png", false},
		{"hud-slots-live-01/000020-finished.png", false},
		{"stage-e-eligibility-live-01/000018-finished.png", false},
		{"stage-d-door-navigation-live-01/000012-finished.png", false},
		{"stage-d-level-panel-live-01/000010-finished.png", false},
	} {
		f, err := os.Open(filepath.Join(root, tc.path))
		if err != nil {
			t.Fatal(err)
		}
		original, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, width := range []int{960, 1600, 2560} {
			img := image.NewRGBA(image.Rect(0, 0, width, width*original.Bounds().Dy()/original.Bounds().Dx()))
			xdraw.CatmullRom.Scale(img, img.Bounds(), original, original.Bounds(), draw.Src, nil)
			c, found, err := UniqueColorComponent(context.Background(), img, img.Bounds(), spec)
			if err != nil || found != tc.positive {
				t.Fatalf("%s width%d: %+v found%v err%v", tc.path, width, c, found, err)
			}
			if found {
				center := c.Box.Min.Add(c.Box.Size().Div(2))
				want := image.Rect(790*width/1600, 250*width/1600, 825*width/1600, 340*width/1600)
				if !center.In(want) {
					t.Fatalf("wrong signal: %s width%d %+v", tc.path, width, c)
				}
			}
			t.Logf("%s width%d found%v pixels%d fraction%.6f box%v", tc.path, width, found, c.Pixels, c.Fraction, c.Box)
		}
	}
}

// Different light-animation frames can fragment the same current signal. These
// checks use full-frame color groups; coordinates below only audit the result.
func TestColorComponentGroupedSavedFrames(t *testing.T) {
	root := os.Getenv("ALICELOOP_COMPONENT_FIXTURES")
	if root == "" {
		t.Skip("set ALICELOOP_COMPONENT_FIXTURES to saved overnight frames")
	}
	for _, tc := range []struct {
		path     string
		positive bool
	}{
		{"stage-d-enter-confirmed-live-01/000009-finished.png", true},
		{"stage-d-to-beacon-live-01/000050-tick.png", true},
		{"stage-d-to-beacon-live-01/000051-tick.png", true},
		{"stage-d-to-beacon-live-01/000052-tick.png", true},
		{"stage-d-to-beacon-live-01/000053-log.png", true},
		{"stage-a-selector-live-01/000032-finished.png", false},
		{"hud-slots-live-01/000020-finished.png", false},
		{"stage-e-eligibility-live-01/000018-finished.png", false},
		{"stage-d-door-navigation-live-01/000012-finished.png", false},
		{"stage-d-level-panel-live-01/000010-finished.png", false},
	} {
		f, err := os.Open(filepath.Join(root, tc.path))
		if err != nil {
			t.Fatal(err)
		}
		original, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, width := range []int{960, 1600, 2560} {
			img := image.NewRGBA(image.Rect(0, 0, width, width*original.Bounds().Dy()/original.Bounds().Dx()))
			xdraw.CatmullRom.Scale(img, img.Bounds(), original, original.Bounds(), draw.Src, nil)
			for _, radius := range []float64{.01, .02} {
				spec := recipe.ColorComponent{Hue: [2]float64{350, 10}, MinSaturation: .8, MinValue: .7, MinArea: .0005, MaxArea: .02, ConnectRadius: radius}
				c, found, err := UniqueColorComponent(context.Background(), img, img.Bounds(), spec)
				if err != nil || found != tc.positive {
					t.Fatalf("%s width%d radius%v: %+v found%v err%v", tc.path, width, radius, c, found, err)
				}
				if found {
					center := c.Box.Min.Add(c.Box.Size().Div(2))
					want := image.Rect(780*width/1600, 120*width/1600, 840*width/1600, 220*width/1600)
					if !center.In(want) {
						t.Fatalf("wrong grouped signal: %s width%d radius%v %+v", tc.path, width, radius, c)
					}
				}
				t.Logf("%s width%d radius%v found%v pixels%d fraction%.6f box%v", tc.path, width, radius, found, c.Pixels, c.Fraction, c.Box)
			}
		}
	}
}
