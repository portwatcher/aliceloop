package ocr_test

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
)

func TestClosedSquaresRequireEveryBorder(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 800, 450))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{40, 45, 60, 255}), image.Point{}, draw.Src)
	for _, b := range []image.Rectangle{image.Rect(50, 60, 110, 120), image.Rect(230, 200, 290, 260)} {
		draw.Draw(img, b, image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.Draw(img, b.Inset(2), image.NewUniform(color.RGBA{40, 45, 60, 255}), image.Point{}, draw.Src)
	}
	// The second is a U-shaped illustration, not a closed control.
	draw.Draw(img, image.Rect(230, 198, 290, 204), image.NewUniform(color.RGBA{40, 45, 60, 255}), image.Point{}, draw.Src)
	boxes, err := ocr.ClosedSquares(context.Background(), img)
	if err != nil {
		t.Fatal(err)
	}
	if len(boxes) != 1 || !image.Pt(80, 90).In(boxes[0]) {
		t.Fatalf("closed controls=%v", boxes)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ocr.ClosedSquares(ctx, img); err == nil {
		t.Fatal("ignored cancellation")
	}
}
