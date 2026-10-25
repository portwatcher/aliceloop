package nav

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// ParseCoordinates accepts labeled or parenthesized OCR tuples, never a lone HUD number.
func ParseCoordinates(text string) (recipe.Point, error) {
	text = strings.NewReplacer("−", "-", "＋", "+", "，", ",", "（", "(", "）", ")").Replace(text)
	if start := strings.Index(text, "("); start >= 0 {
		if end := strings.Index(text[start:], ")"); end >= 0 {
			text = text[start+1 : start+end]
		}
	}
	nums := number.FindAllString(text, -1)
	if len(nums) != 2 && len(nums) != 3 {
		return recipe.Point{}, fmt.Errorf("expected 2 or 3 coordinates, got %d in %q", len(nums), text)
	}
	vals := [3]float64{}
	for i, s := range nums {
		v, e := strconv.ParseFloat(s, 64)
		if e != nil {
			return recipe.Point{}, e
		}
		vals[i] = v
	}
	return recipe.Point{X: vals[0], Y: vals[1], Z: vals[2]}, nil
}

// HUDCoords localizes from a coordinate readout the game draws on screen,
// such as "(1240.2, 842.0, 110.0)". Heading comes from the displacement
// after a forward move (differential probing).
type HUDCoords struct{ ROI string }

func (HUDCoords) Name() string { return recipe.LocalizerHUDCoords }

func (h HUDCoords) Locate(f Frame) (Fix, bool, error) {
	text, ok := f.Readings[h.ROI]
	if !ok {
		return Fix{}, false, nil
	}
	p, err := ParseCoordinates(text)
	if err != nil {
		return Fix{}, false, fmt.Errorf("ROI %s: %w", h.ROI, err)
	}
	return Fix{Position: p, Absolute: true}, true, nil
}
