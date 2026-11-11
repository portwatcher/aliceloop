package maaext

import (
	"image"
	"image/color"
	"strings"
	"testing"
)

// A driver's raw frame at twice the recipe's size comes out at the
// recipe's size, each pixel the mean of the four it covers; one already
// at that size is passed through; one of another aspect ratio is refused.
func TestLiveFramesAreScaledToTheRecipesSize(t *testing.T) {
	raw := image.NewRGBA(image.Rect(0, 0, 5120, 2880))
	for y := 0; y < 2880; y++ {
		for x := 0; x < 5120; x++ {
			v := uint8(0)
			if x%2 == 0 {
				v = 200
			}
			raw.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	img, err := scaleFrame(raw, 2560, 1440)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 2560 || b.Dy() != 1440 {
		t.Fatalf("scaled to %v", b)
	}
	if r, _, _, _ := img.At(1000, 700).RGBA(); r>>8 < 90 || r>>8 > 110 {
		t.Fatalf("a scaled pixel reads %d, the mean of 200 and 0 is 100", r>>8)
	}
	same := image.NewRGBA(image.Rect(0, 0, 2560, 1440))
	if got, err := scaleFrame(same, 2560, 1440); err != nil || got != image.Image(same) {
		t.Fatalf("a frame at the size: %v", err)
	}
	if _, err := scaleFrame(image.NewRGBA(image.Rect(0, 0, 1920, 1200)), 2560, 1440); err == nil || !strings.Contains(err.Error(), "aspect ratio") {
		t.Fatalf("a 16:10 frame: %v", err)
	}
}
