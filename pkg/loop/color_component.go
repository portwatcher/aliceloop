package loop

import (
	"context"
	"fmt"
	"image"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func colorComponentReading(ctx context.Context, img image.Image, name string, roi recipe.ROI) (string, []bridge.TextBlock, error) {
	if roi.Component == nil {
		return "", nil, fmt.Errorf("color_component needs component bounds")
	}
	region, err := bridge.PixelRect(img, roi.Rect)
	if err != nil {
		return "", nil, err
	}
	c, found, err := ocr.UniqueColorComponent(ctx, img, region, *roi.Component)
	if err != nil || !found {
		return "", nil, err
	}
	reading := fmt.Sprintf("component pixels %d fraction %.6f at %d,%d", c.Pixels, c.Fraction, c.Box.Min.X+c.Box.Dx()/2, c.Box.Min.Y+c.Box.Dy()/2)
	return reading, []bridge.TextBlock{{Text: name, Confidence: 1, X: c.Box.Min.X, Y: c.Box.Min.Y, W: c.Box.Dx(), H: c.Box.Dy()}}, nil
}
