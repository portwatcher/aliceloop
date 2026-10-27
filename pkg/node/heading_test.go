package node

import (
	"image"
	"image/color"
	"testing"
)

// arrowImage draws a cyan isosceles triangle on a grey 64x64 frame with its
// apex 12 px from the centre in direction (dx, dy) and its base behind it.
func arrowImage(dx, dy int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	grey := color.RGBA{90, 110, 120, 255}
	cyan := color.RGBA{40, 200, 240, 255}
	cx, cy := 32, 32
	ax, ay := cx+12*dx, cy+12*dy
	px, py := -dy, dx
	b1x, b1y := cx-6*dx+7*px, cy-6*dy+7*py
	b2x, b2y := cx-6*dx-7*px, cy-6*dy-7*py
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			if inTriangle(x, y, ax, ay, b1x, b1y, b2x, b2y) {
				img.Set(x, y, cyan)
			} else {
				img.Set(x, y, grey)
			}
		}
	}
	return img
}

func inTriangle(x, y, x1, y1, x2, y2, x3, y3 int) bool {
	d1 := (x-x2)*(y1-y2) - (x1-x2)*(y-y2)
	d2 := (x-x3)*(y2-y3) - (x2-x3)*(y-y3)
	d3 := (x-x1)*(y3-y1) - (x3-x1)*(y-y1)
	neg := d1 < 0 || d2 < 0 || d3 < 0
	pos := d1 > 0 || d2 > 0 || d3 > 0
	return !(neg && pos)
}

func TestHeadingReadsTheArrowApexClockwiseFromUp(t *testing.T) {
	p := HeadingParams{ROI: [4]int{0, 0, 64, 64}, Lower: [3]int{0, 160, 200}, Upper: [3]int{110, 255, 255}}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ dx, dy, want int }{{0, -1, 0}, {1, 0, 90}, {0, 1, 180}, {-1, 0, 270}} {
		r, ok := p.Read(arrowImage(tc.dx, tc.dy))
		if !ok {
			t.Fatalf("direction (%d,%d): no reading (%d pixels)", tc.dx, tc.dy, r.Pixels)
		}
		diff := (r.Degrees-tc.want+540)%360 - 180
		if diff < -8 || diff > 8 {
			t.Errorf("direction (%d,%d): got %d, want %d", tc.dx, tc.dy, r.Degrees, tc.want)
		}
		if r.Box.W <= 0 || r.Box.H <= 0 {
			t.Errorf("direction (%d,%d): no marker box", tc.dx, tc.dy)
		}
	}
	if _, ok := p.Read(image.NewRGBA(image.Rect(0, 0, 64, 64))); ok {
		t.Error("an empty frame read a heading")
	}
	flood := HeadingParams{ROI: [4]int{0, 0, 64, 64}, Lower: [3]int{0, 0, 0}, Upper: [3]int{255, 255, 255}, MaxPixels: 100}
	if _, ok := flood.Read(arrowImage(1, 0)); ok {
		t.Error("a flooded marker read a heading")
	}
	for _, bad := range []HeadingParams{
		{ROI: [4]int{0, 0, 0, 64}},
		{ROI: [4]int{0, 0, 64, 64}, Lower: [3]int{200, 0, 0}, Upper: [3]int{100, 255, 255}},
		{ROI: [4]int{0, 0, 64, 64}, MinPixels: 50, MaxPixels: 10},
	} {
		if bad.Validate() == nil {
			t.Errorf("%+v validated", bad)
		}
	}
}
