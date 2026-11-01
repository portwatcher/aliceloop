package nav

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrNoFix is a frame that gave no position because of what it shows: the HUD
// faded or OCR misread it. It says nothing about the frames after it, unlike
// other localizer errors.
var ErrNoFix = errors.New("no position on this frame")

// ParseCoordinates accepts labeled or parenthesized OCR tuples, never a lone HUD number.
func ParseCoordinates(text string) (Point, error) {
	text = strings.NewReplacer("−", "-", "＋", "+", "，", ",", "（", "(", "）", ")").Replace(text)
	if start := strings.Index(text, "("); start >= 0 {
		if end := strings.Index(text[start:], ")"); end >= 0 {
			text = text[start+1 : start+end]
		}
	}
	nums := number.FindAllString(text, -1)
	if len(nums) != 2 && len(nums) != 3 {
		return Point{}, fmt.Errorf("expected 2 or 3 coordinates, got %d in %q", len(nums), text)
	}
	vals := [3]float64{}
	for i, s := range nums {
		v, e := strconv.ParseFloat(s, 64)
		if e != nil {
			return Point{}, e
		}
		vals[i] = v
	}
	return Point{X: vals[0], Y: vals[1], Z: vals[2]}, nil
}

// HUDCoords localizes from a coordinate readout the game draws on screen,
// such as "(1240.2, 842.0, 110.0)". Heading comes from the displacement
// after a forward move (differential probing).
type HUDCoords struct{ ROI string }

func (HUDCoords) Name() string { return LocalizerHUDCoords }

func (h HUDCoords) Locate(f Frame) (Fix, bool, error) {
	text, ok := f.Readings[h.ROI]
	if !ok {
		return Fix{}, false, nil
	}
	p, err := ParseCoordinates(text)
	if err != nil {
		return Fix{}, false, fmt.Errorf("%w: ROI %s: %v", ErrNoFix, h.ROI, err)
	}
	return Fix{Position: p, Absolute: true}, true, nil
}
