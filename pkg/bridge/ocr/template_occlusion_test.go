package ocr

import (
	"image"
	"image/color"
	"testing"
)

func TestTemplateOcclusionUsesAlphaRatherThanBox(t *testing.T) {
	target := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			target.SetNRGBA(x, y, color.NRGBA{200, 150, 100, 255})
		}
	}
	occluder := image.NewNRGBA(target.Bounds())
	for y := 0; y < 8; y++ {
		occluder.SetNRGBA(0, y, color.NRGBA{20, 200, 255, 255})
	}
	box := image.Rect(100, 200, 108, 208)
	got, err := TemplateOcclusion(target, box, occluder, box, 0)
	if err != nil || got != .125 {
		t.Fatalf("bounding box substituted for support: %f %v", got, err)
	}
	got, err = TemplateOcclusion(target, box.Add(image.Pt(1, 0)), occluder, box, 0)
	if err != nil || got != 0 {
		t.Fatalf("transparent overlap accepted: %f %v", got, err)
	}
	for _, angle := range []float64{0, 45} {
		if _, err := TemplateOcclusion(target, box, target, box, angle); err == nil {
			t.Fatal("opaque bounding box accepted as an occlusion mask")
		}
	}
}
