package nav

import (
	"fmt"
	"image"
	"math"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func textControlSection(blocks []bridge.TextBlock, s recipe.UISelector) (float64, float64, error) {
	boundary := func(label string) (bridge.TextBlock, error) {
		var matches []bridge.TextBlock
		for _, b := range blocks {
			if b.Confidence >= .6 && b.W > 0 && b.H > 0 && strings.Contains(strings.ToLower(b.Text), strings.ToLower(label)) {
				matches = append(matches, b)
			}
		}
		if len(matches) != 1 {
			return bridge.TextBlock{}, fmt.Errorf("boundary %q needs one visible text match; found %d", label, len(matches))
		}
		return matches[0], nil
	}
	low, high := math.Inf(-1), math.Inf(1)
	if s.Below != "" {
		b, err := boundary(s.Below)
		if err != nil {
			return 0, 0, err
		}
		low = float64(b.Y + b.H)
	}
	if s.Above != "" {
		b, err := boundary(s.Above)
		if err != nil {
			return 0, 0, err
		}
		high = float64(b.Y)
	}
	if low >= high {
		return 0, 0, fmt.Errorf("text section boundaries are reversed")
	}
	return low, high, nil
}

func controlIsText(box image.Rectangle, blocks []bridge.TextBlock) bool {
	for _, text := range blocks {
		if text.Confidence < .6 || text.W <= 0 || text.H <= 0 {
			continue
		}
		overlap := box.Intersect(image.Rect(text.X, text.Y, text.X+text.W, text.Y+text.H))
		if float64(overlap.Dx()*overlap.Dy()) > .6*float64(box.Dx()*box.Dy()) {
			return true
		}
	}
	return false
}
