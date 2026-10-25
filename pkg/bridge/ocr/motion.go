package ocr

import (
	"fmt"
	"image"
)

// MotionScore returns the mean absolute luminance change between two frames
// inside region, in 0–1, from a coarse sample grid. It needs no coordinates,
// so games without a position HUD can still tell a moving view from a stuck
// one. Identical frames score 0; a scrolling world view scores well above the
// sensor noise of a static menu.
func MotionScore(prev, cur image.Image, region image.Rectangle) (float64, error) {
	if prev == nil || cur == nil {
		return 0, fmt.Errorf("motion needs two frames")
	}
	region = region.Intersect(cur.Bounds()).Intersect(prev.Bounds())
	if region.Empty() {
		return 0, fmt.Errorf("motion ROI is empty")
	}
	step := 1
	for (region.Dx()/step)*(region.Dy()/step) > 64*36 {
		step++
	}
	var sum float64
	n := 0
	for y := region.Min.Y; y < region.Max.Y; y += step {
		for x := region.Min.X; x < region.Max.X; x += step {
			sum += abs(luma(cur.At(x, y).RGBA()) - luma(prev.At(x, y).RGBA()))
			n++
		}
	}
	if n == 0 {
		return 0, fmt.Errorf("motion ROI is empty")
	}
	return sum / float64(n) / 65535, nil
}

func luma(r, g, b, _ uint32) int {
	return int((r*299 + g*587 + b*114) / 1000)
}
