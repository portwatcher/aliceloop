package win32

import (
	"image"
	"image/color"
	"testing"
)

func filled(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, 255
	}
	return img
}

// A local capture is trusted only when it shows the helper's picture: the
// same scene a moment later matches, a frozen or empty picture does not
// (live, 2026-11-17: the run stood still on one), nor one of another size.
func TestSameFrame(t *testing.T) {
	scene := filled(2560, 1440, color.RGBA{120, 80, 60, 255})
	moved := filled(2560, 1440, color.RGBA{128, 84, 52, 255})
	for y := 600; y < 700; y++ { // something moved across part of it
		for x := 1000; x < 1400; x++ {
			moved.Set(x, y, color.RGBA{250, 250, 250, 255})
		}
	}
	if !sameFrame(scene, moved) {
		t.Fatal("the same scene a moment later does not match")
	}
	if sameFrame(scene, filled(2560, 1440, color.RGBA{})) {
		t.Fatal("an empty picture matches the game's")
	}
	if sameFrame(scene, filled(2560, 1440, color.RGBA{20, 30, 200, 255})) {
		t.Fatal("another picture matches the game's")
	}
	if sameFrame(scene, filled(1280, 720, color.RGBA{120, 80, 60, 255})) {
		t.Fatal("a picture of another size matches")
	}
}

// Beside the elevated helper raw captures are this process's own until one
// failed or did not match the helper's.
func TestCapturesLocally(t *testing.T) {
	d := &Driver{}
	if !d.CapturesLocally() {
		t.Fatal("a driver without the helper does not capture locally")
	}
	d.remote = &elevatedController{}
	if !d.CapturesLocally() {
		t.Fatal("beside the helper the first captures are not local")
	}
	d.useRemote()
	if d.CapturesLocally() {
		t.Fatal("after a mismatch the captures stay local")
	}
}
