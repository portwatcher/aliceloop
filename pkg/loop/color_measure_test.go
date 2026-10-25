package loop

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestColorMeasurementsReachConditionsWithoutOCR(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 80, 80))
	e := &Engine{}
	roi := recipe.ROI{Rect: [4]float64{0, 0, 1, 1}, Type: "color_fraction", Color: "#ffffff", Tolerance: .04}
	text, blocks, err := e.recognizeROI(context.Background(), img, "meter", roi, nil)
	if err != nil || text != "0.0000" || len(blocks) != 0 {
		t.Fatalf("zero lost: %q %v %v", text, blocks, err)
	}
	max := .35
	low := recipe.Condition{All: []recipe.Condition{{ROI: "selected", NotEmpty: true}, {ROI: "meter", Max: &max}}}
	if low.Match(map[string]string{"selected": "", "meter": text}, "") {
		t.Fatal("missing UI was treated as low meter")
	}

	draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(0, 20, 80, 40), image.NewUniform(color.Black), image.Point{}, draw.Src)
	min := .5
	roi.Type, roi.Rank = "color_rank", &recipe.ColorRank{Parts: 4, Axis: "vertical", Order: "min", MinGap: .1, ReferenceMin: &min}
	text, blocks, err = e.recognizeROI(context.Background(), img, "selected", roi, nil)
	if err != nil || text != "2" || len(blocks) != 1 || blocks[0].Y != 20 {
		t.Fatalf("rank: %q %v %v", text, blocks, err)
	}
	if !low.Match(map[string]string{"selected": text, "meter": "0.2"}, "") {
		t.Fatal("present low meter not actionable")
	}
	draw.Draw(img, img.Bounds(), image.NewUniform(color.Black), image.Point{}, draw.Src)
	text, blocks, err = e.recognizeROI(context.Background(), img, "selected", roi, nil)
	if err != nil || text != "" || len(blocks) != 0 {
		t.Fatalf("absent UI: %q %v %v", text, blocks, err)
	}
}
