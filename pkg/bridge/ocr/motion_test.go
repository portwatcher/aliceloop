package ocr

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
)

func uniform(c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 200, 120))
	draw.Draw(img, img.Bounds(), &image.Uniform{c}, image.Point{}, draw.Src)
	return img
}

func TestMotionScore(t *testing.T) {
	dark := uniform(color.RGBA{20, 20, 20, 255})
	region := image.Rect(0, 0, 200, 120)
	if score, err := MotionScore(dark, uniform(color.RGBA{20, 20, 20, 255}), region); err != nil || score != 0 {
		t.Fatalf("identical frames: %v %v", score, err)
	}
	half := uniform(color.RGBA{20, 20, 20, 255})
	draw.Draw(half, image.Rect(0, 0, 100, 120), &image.Uniform{color.RGBA{240, 240, 240, 255}}, image.Point{}, draw.Src)
	score, err := MotionScore(dark, half, region)
	if err != nil || score < .35 || score > .55 {
		t.Fatalf("half-changed frame: %v %v", score, err)
	}
	if sub, err := MotionScore(dark, half, image.Rect(120, 0, 200, 120)); err != nil || sub != 0 {
		t.Fatalf("unchanged sub-region: %v %v", sub, err)
	}
	if _, err := MotionScore(nil, half, region); err == nil {
		t.Fatal("missing previous frame accepted")
	}
	if _, err := MotionScore(dark, half, image.Rect(500, 500, 600, 600)); err == nil {
		t.Fatal("region outside frame accepted")
	}
}
