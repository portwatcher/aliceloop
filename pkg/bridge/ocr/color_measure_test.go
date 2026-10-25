package ocr

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"
)

func TestColorFractionReadsMeterWithOverlaidText(t *testing.T) {
	for _, width := range []int{160, 200, 240} {
		img := image.NewRGBA(image.Rect(11, 7, 11+width, 27))
		draw.Draw(img, img.Bounds(), image.NewUniform(color.Black), image.Point{}, draw.Src)
		bar := image.Rect(11, 7, 11+width*3/5, 27)
		draw.Draw(img, bar, image.NewUniform(color.RGBA{32, 200, 48, 255}), image.Point{}, draw.Src)
		// White digit strokes obscure most of some columns, but not the meter's
		// complete height. Pixel area drops; projected coverage remains 60%.
		for x := 20; x < width/2; x += 9 {
			draw.Draw(img, image.Rect(x, 7, x+3, 22), image.NewUniform(color.White), image.Point{}, draw.Src)
		}
		score, box, err := ColorFraction(img, img.Bounds(), "#20c830", .01, "horizontal", .2)
		if err != nil || math.Abs(score-.6) > .001 || box != bar {
			t.Fatalf("width %d: score=%v box=%v err=%v", width, score, box, err)
		}
	}
	blank := image.NewRGBA(image.Rect(0, 0, 100, 10))
	for _, axis := range []string{"", "horizontal", "vertical"} {
		score, box, err := ColorFraction(blank, blank.Bounds(), "#20c830", .01, axis, .1)
		if err != nil || score != 0 || !box.Empty() {
			t.Fatalf("zero coverage %q: %v %v %v", axis, score, box, err)
		}
	}
}

func TestColorRankIsRelativeAndRejectsMissingReferences(t *testing.T) {
	min := .6
	for _, size := range []int{40, 60, 90} {
		for selected := 0; selected < 4; selected++ {
			img := image.NewRGBA(image.Rect(3, 9, 3+size, 9+4*size))
			draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
			// The distinct sample can change with its background; no character
			// image or exact background is a template in this measurement.
			for _, shade := range []uint8{20, 100, 180} {
				draw.Draw(img, image.Rect(3, 9+selected*size, 3+size, 9+(selected+1)*size), image.NewUniform(color.RGBA{shade, shade, shade, 255}), image.Point{}, draw.Src)
				scores, boxes, err := ColorRank(img, img.Bounds(), "#ffffff", .04, 4, "vertical")
				index, gap := SelectColorRank(scores, "min", .2, &min, nil)
				if err != nil || index != selected+1 || gap < .2 || len(boxes) != 4 {
					t.Fatalf("size %d selected %d shade %d: %v index=%d gap=%v err=%v", size, selected, shade, scores, index, gap, err)
				}
			}
		}
	}
	for _, scores := range [][]float64{
		{0, 0, 0, 0}, {.9, .9, .9, .9}, {0, .9, .1, .9}, {.7, .8, .9, 1}, {0, math.NaN(), 1, 1},
	} {
		if index, _ := SelectColorRank(scores, "min", .2, &min, nil); index != 0 {
			t.Fatalf("ambiguous or absent UI selected: %v -> %d", scores, index)
		}
	}
	max := .3
	if index, gap := SelectColorRank([]float64{.1, .9, .2}, "max", .2, nil, &max); index != 2 || gap < .6 {
		t.Fatalf("max selection: %d %v", index, gap)
	}
}

func TestColorMeasurementRejectsInvalidInputs(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for _, args := range []struct {
		parts int
		axis  string
	}{{1, "vertical"}, {17, "vertical"}, {8, "vertical"}, {2, "diagonal"}} {
		if _, _, err := ColorRank(img, img.Bounds(), "#ffffff", .1, args.parts, args.axis); err == nil {
			t.Fatalf("accepted invalid rank %+v", args)
		}
	}
	for _, coverage := range []float64{-1, 1.1, math.NaN()} {
		if _, _, err := ColorFraction(img, img.Bounds(), "#ffffff", .1, "horizontal", coverage); err == nil {
			t.Fatalf("accepted coverage %v", coverage)
		}
	}
}
