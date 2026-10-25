package ocr

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"
)

func TestKeyHintCandidatesGeometryAndBounds(t *testing.T) {
	for _, scale := range []int{1, 2, 3} {
		im := image.NewRGBA(image.Rect(11, 17, 11+320*scale, 17+180*scale))
		cap := image.Rect(11+30*scale, 17+50*scale, 11+42*scale, 17+60*scale)
		draw.Draw(im, cap, &image.Uniform{color.White}, image.Point{}, draw.Src)
		// Saturated bright color and a long thin border are not key caps.
		draw.Draw(im, image.Rect(11+70*scale, 17+50*scale, 11+82*scale, 17+60*scale), &image.Uniform{color.RGBA{255, 0, 0, 255}}, image.Point{}, draw.Src)
		draw.Draw(im, image.Rect(11+100*scale, 17+50*scale, 11+140*scale, 17+52*scale), &image.Uniform{color.White}, image.Point{}, draw.Src)
		boxes, err := KeyHintCandidates(context.Background(), im)
		if err != nil || len(boxes) != 1 || boxes[0] != cap {
			t.Fatalf("scale=%d boxes=%v error=%v", scale, boxes, err)
		}
	}
}

type hintBoundsOnly struct{ image.Rectangle }

func (im hintBoundsOnly) Bounds() image.Rectangle { return im.Rectangle }
func (hintBoundsOnly) ColorModel() color.Model    { return color.RGBAModel }
func (hintBoundsOnly) At(int, int) color.Color    { panic("pixel limit must precede access") }

func TestKeyHintCandidatesRejectsUnboundedOrCanceledWork(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := KeyHintCandidates(ctx, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != context.Canceled {
		t.Fatal(err)
	}
	if _, err := KeyHintCandidates(context.Background(), hintBoundsOnly{image.Rect(0, 0, 100000, 100000)}); err == nil {
		t.Fatal("oversized frame accepted")
	}
	if _, err := KeyHintCandidates(context.Background(), nil); err == nil {
		t.Fatal("nil frame accepted")
	}
	im := image.NewRGBA(image.Rect(0, 0, 1200, 720))
	for y := 0; y < 10; y++ {
		for x := 0; x < 13; x++ {
			draw.Draw(im, image.Rect(20+x*70, 20+y*60, 32+x*70, 30+y*60), &image.Uniform{color.White}, image.Point{}, draw.Src)
		}
	}
	if boxes, err := KeyHintCandidates(context.Background(), im); err == nil || !strings.Contains(err.Error(), "too many") || len(boxes) != 0 {
		t.Fatalf("candidate overflow was silently truncated: %v %v", boxes, err)
	}
}
