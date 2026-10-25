package loop

import (
	"fmt"
	"image"
	"strconv"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func colorMeasurement(img image.Image, name string, roi recipe.ROI) (string, []bridge.TextBlock, error) {
	rect, err := bridge.PixelRect(img, roi.Rect)
	if err != nil {
		return "", nil, err
	}
	if roi.Type == "color_fraction" {
		score, box, err := ocr.ColorFraction(img, rect, roi.Color, roi.Tolerance, roi.ColorAxis, roi.MinCoverage)
		if err != nil {
			return "", nil, err
		}
		text := fmt.Sprintf("%.4f", score)
		var blocks []bridge.TextBlock
		if !box.Empty() {
			blocks = []bridge.TextBlock{{Text: name, Confidence: score, X: box.Min.X, Y: box.Min.Y, W: box.Dx(), H: box.Dy()}}
		}
		return text, blocks, nil
	}
	if roi.Rank == nil {
		return "", nil, fmt.Errorf("ROI %s: color rank missing", name)
	}
	r := roi.Rank
	scores, boxes, err := ocr.ColorRank(img, rect, roi.Color, roi.Tolerance, r.Parts, r.Axis)
	if err != nil {
		return "", nil, err
	}
	index, gap := ocr.SelectColorRank(scores, r.Order, r.MinGap, r.ReferenceMin, r.ReferenceMax)
	if index == 0 {
		return "", nil, nil
	}
	text, box := strconv.Itoa(index), boxes[index-1]
	return text, []bridge.TextBlock{{Text: text, Confidence: gap, X: box.Min.X, Y: box.Min.Y, W: box.Dx(), H: box.Dy()}}, nil
}
