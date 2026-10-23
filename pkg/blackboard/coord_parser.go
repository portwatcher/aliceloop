package blackboard

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

var number = regexp.MustCompile(`[-+]?\d+(?:\.\d+)?`)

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
