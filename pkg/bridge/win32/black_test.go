package win32

import (
	"image"
	"image/color"
	"testing"
)

// A frame this process cannot read back is black; one with anything on it,
// a dim scene included, is not.
func TestBlackFrame(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2560, 1440))
	if !black(img) {
		t.Fatal("an empty frame is not black")
	}
	img.Set(2560*3/8, 1440*5/8, color.RGBA{0, 0, 1, 255})
	if black(img) {
		t.Fatal("a frame with a pixel lit at a sampled point is black")
	}
	if !black(image.NewRGBA(image.Rect(0, 0, 0, 0))) {
		t.Fatal("an empty image is not black")
	}
}

// Beside the elevated helper raw captures are this process's own until one
// proved it cannot read the window back.
func TestCapturesLocally(t *testing.T) {
	d := &Driver{}
	if !d.CapturesLocally() {
		t.Fatal("a driver without the helper does not capture locally")
	}
	d.remote = &elevatedController{}
	if !d.CapturesLocally() {
		t.Fatal("beside the helper the first captures are not local")
	}
	d.remoteCapture = true
	if d.CapturesLocally() {
		t.Fatal("after a black local frame the captures stay local")
	}
}
