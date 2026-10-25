package loop

import (
	"image"
	"image/color"
	"image/draw"
	"testing"

	xdraw "golang.org/x/image/draw"
)

func TestUIFocusIsolationPreservesEntireCap(t *testing.T) {
	for _, kind := range []string{"F", "E", "P", "blank", "edge"} {
		bounds := image.Rect(11, 17, 211, 117)
		cap := image.Rect(80, 50, 110, 75)
		if kind == "edge" {
			cap = image.Rect(11, 17, 41, 42)
		}
		clean := image.NewRGBA(bounds)
		draw.Draw(clean, bounds, &image.Uniform{color.White}, image.Point{}, draw.Src)
		// Thin strokes include all three E bars and the P loop. Trimming a
		// bar or a cap edge would incorrectly change a different letter to F.
		if kind != "blank" {
			stroke := func(r image.Rectangle) {
				draw.Draw(clean, r.Add(cap.Min), &image.Uniform{color.Black}, image.Point{}, draw.Src)
			}
			stroke(image.Rect(6, 4, 9, 22))
			stroke(image.Rect(6, 4, 25, 7))
			stroke(image.Rect(6, 12, 22, 15))
			if kind == "E" {
				stroke(image.Rect(6, 19, 25, 22))
			}
			if kind == "P" {
				stroke(image.Rect(22, 4, 25, 15))
			}
		}
		noisy := image.NewRGBA(bounds)
		draw.Draw(noisy, bounds, &image.Uniform{color.RGBA{40, 10, 20, 255}}, image.Point{}, draw.Src)
		draw.Draw(noisy, cap, clean, cap.Min, draw.Src)
		// An external bright pointer and dark letter never enter the OCR
		// input, including when they lie inside its padded crop.
		draw.Draw(noisy, image.Rect(cap.Max.X, cap.Min.Y+7, cap.Max.X+4, cap.Min.Y+12), &image.Uniform{color.White}, image.Point{}, draw.Src)
		got, capOnZoom := isolateKeyHint(noisy, cap)
		crop := cap.Inset(-max(2, cap.Dy()/5)).Intersect(bounds)
		want := image.NewRGBA(got.Bounds())
		xdraw.CatmullRom.Scale(want, want.Bounds(), clean, crop, xdraw.Src, nil)
		for y := 0; y < got.Bounds().Dy(); y++ {
			for x := 0; x < got.Bounds().Dx(); x++ {
				if got.RGBAAt(x, y) != want.RGBAAt(x, y) {
					t.Fatalf("%s altered cap pixels or retained external scene at %d,%d", kind, x, y)
				}
			}
		}
		if !capOnZoom.In(got.Bounds()) || capOnZoom.Empty() {
			t.Fatalf("invalid cap mapping for %s: %v in %v", kind, capOnZoom, got.Bounds())
		}
	}
}
