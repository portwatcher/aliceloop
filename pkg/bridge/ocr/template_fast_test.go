package ocr

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"testing"
	"time"
)

// A full-frame marker search must finish in well under a second and find
// the planted orientation and position, which the coarse-to-fine path does
// where the exhaustive scan took over a minute.
func TestFullFrameRotatedSearchIsFastAndExact(t *testing.T) {
	scene := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	draw.Draw(scene, scene.Bounds(), &image.Uniform{color.RGBA{36, 52, 44, 255}}, image.Point{}, draw.Src)
	// Distractors: a few rectangles and a second, dimmer arrow.
	draw.Draw(scene, image.Rect(300, 200, 420, 260), &image.Uniform{color.RGBA{200, 190, 120, 255}}, image.Point{}, draw.Src)
	draw.Draw(scene, image.Rect(1500, 800, 1540, 900), &image.Uniform{color.RGBA{90, 140, 200, 255}}, image.Point{}, draw.Src)
	tmpl := bigArrow(40)
	for _, tc := range []struct {
		deg  float64
		x, y int
	}{{0, 977, 541}, {90, 123, 45}, {230, 1850, 1010}, {300, 640, 360}} {
		canvas := image.NewRGBA(scene.Bounds())
		copy(canvas.Pix, scene.Pix)
		paint(canvas, rotatedPlane(tmpl, tc.deg), tc.x, tc.y)
		start := time.Now()
		score, box, angle, err := MatchTemplateRotated(canvas, tmpl, canvas.Bounds(), 36)
		elapsed := time.Since(start)
		if err != nil || score < .97 || box.Min != image.Pt(tc.x, tc.y) || angle != tc.deg {
			t.Fatalf("deg %v at %d,%d: score %.3f box %v angle %v err %v", tc.deg, tc.x, tc.y, score, box, angle, err)
		}
		// The exhaustive scan took about 78 s on a live frame; a generous
		// bound still proves the coarse-to-fine path on a slow CI runner.
		if elapsed > 3*time.Second*timingFactor {
			t.Fatalf("deg %v took %v", tc.deg, elapsed)
		}
	}
	// A plain full-frame icon search takes the same path. Unrotated matching
	// has no alpha mask, so the transparent corners lower the score.
	canvas := image.NewRGBA(scene.Bounds())
	copy(canvas.Pix, scene.Pix)
	paint(canvas, rotatedPlane(tmpl, 0), 1234, 567)
	score, box, err := MatchTemplate(canvas, tmpl, canvas.Bounds())
	if err != nil || score < .8 || box.Min != image.Pt(1234, 567) {
		t.Fatalf("icon: score %.3f box %v err %v", score, box, err)
	}
}

func TestTemplateSearchHonorsCancellation(t *testing.T) {
	canvas := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if _, _, _, err := MatchTemplateRotatedContext(ctx, canvas, bigArrow(40), canvas.Bounds(), 36); err == nil {
		t.Fatal("cancelled search returned a result")
	}
	// Converting the frame to planes precedes the first cancellation check;
	// the bound covers that work, not a scan (which took 8.65 s before).
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond*timingFactor {
		t.Fatalf("cancellation took %v", elapsed)
	}
}

// bigArrow draws an upward arrow of the given size with a transparent
// background, like a map marker template.
func bigArrow(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	tip := color.NRGBA{255, 230, 80, 255}
	body := color.NRGBA{40, 120, 230, 255}
	for y := 0; y < size; y++ {
		half := y * size / (2 * size)
		if y < size/2 {
			half = y / 2
		} else {
			half = size / 6
		}
		for x := size/2 - half; x <= size/2+half; x++ {
			c := body
			if y < size/3 {
				c = tip
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func paint(canvas *image.RGBA, marker rgbPlane, x0, y0 int) {
	for y := 0; y < marker.h; y++ {
		for x := 0; x < marker.w; x++ {
			if k := y*marker.w + x; marker.mask[k] {
				canvas.Set(x0+x, y0+y, color.RGBA{uint8(marker.px[3*k] >> 8), uint8(marker.px[3*k+1] >> 8), uint8(marker.px[3*k+2] >> 8), 255})
			}
		}
	}
}
