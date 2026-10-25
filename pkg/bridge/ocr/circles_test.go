package ocr

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
)

func TestClosedCirclesRequireCircularPerimeter(t *testing.T) {
	for _, mode := range []string{"closed", "open", "square", "blank"} {
		t.Run(mode, func(t *testing.T) {
			img := image.NewRGBA(image.Rect(10, 20, 490, 340))
			center := image.Pt(180, 160)
			for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
				for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
					dx, dy := x-center.X, y-center.Y
					r := math.Hypot(float64(dx), float64(dy))
					v := uint8(30)
					border := r >= 28 && r <= 32
					if mode == "open" && dx > 0 && dy > 0 {
						border = false
					}
					if mode == "square" {
						border = max(absInt(dx), absInt(dy)) >= 28 && max(absInt(dx), absInt(dy)) <= 32
					}
					if border && mode != "blank" {
						v = 240
					}
					img.SetRGBA(x, y, color.RGBA{v, v, v, 255})
				}
			}
			circles, err := ClosedCircles(context.Background(), img)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, b := range circles {
				found = found || center.In(b) && b.Dx() >= 50 && b.Dx() <= 72
			}
			if found != (mode == "closed") {
				t.Fatalf("mode %s found=%v circles=%v", mode, found, circles)
			}
		})
	}
}

func TestClosedCirclesCancellationAndMissingImage(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ClosedCircles(ctx, image.NewRGBA(image.Rect(0, 0, 50, 50))); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	for _, img := range []image.Image{nil, image.NewRGBA(image.Rect(0, 0, 0, 0))} {
		if _, err := ClosedCircles(context.Background(), img); err == nil {
			t.Fatal("missing image accepted")
		}
	}
	ctx, cancel = context.WithCancel(context.Background())
	img := &cancelCircleImage{Image: image.NewRGBA(image.Rect(0, 0, 800, 450)), cancel: cancel}
	if _, err := ClosedCircles(ctx, img); !errors.Is(err, context.Canceled) {
		t.Fatalf("mid-detection cancellation: %v", err)
	}
}

type cancelCircleImage struct {
	image.Image
	cancel context.CancelFunc
}

func (i *cancelCircleImage) At(x, y int) color.Color {
	i.cancel()
	return i.Image.At(x, y)
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
