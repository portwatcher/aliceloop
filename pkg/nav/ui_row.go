package nav

import (
	"fmt"
	"image"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// TextControlRow requires one complete, equally sized, aligned and nearly
// equally spaced row inside a section identified by current screen text.
// Components include every related circle, never just the leftmost N items.
// Missing, additional, ambiguous or malformed observations fail closed.
func TextControlRow(blocks []bridge.TextBlock, circles, squares []image.Rectangle, s recipe.UISelector, indexText string) (bridge.TextBlock, error) {
	if err := s.Validate(); err != nil {
		return bridge.TextBlock{}, err
	}
	if s.Shape != "circle" {
		return bridge.TextBlock{}, fmt.Errorf("control row requires a circle selector")
	}
	index, err := circleRowIndex(s, indexText)
	if err != nil {
		return bridge.TextBlock{}, err
	}
	low, high, err := textControlSection(blocks, s)
	if err != nil {
		return bridge.TextBlock{}, err
	}
	if len(circles) > 2048 || len(squares) > 2048 {
		return bridge.TextBlock{}, fmt.Errorf("too many controls to resolve a unique row")
	}
	var candidates []image.Rectangle
	for _, b := range circles {
		if b.Empty() || float64(b.Min.Y) < low || float64(b.Max.Y) > high || controlIsText(b, blocks) {
			continue
		}
		// Rounded decorations within a visible framed card are not separate
		// circular controls. Slack is relative to the detected card, never a
		// page-specific pixel offset.
		inCard := false
		for _, square := range squares {
			slack := int(math.Ceil(.08 * float64(min(square.Dx(), square.Dy()))))
			if !square.Empty() && b.In(square.Inset(-slack)) {
				inCard = true
				break
			}
		}
		if !inCard {
			candidates = append(candidates, b)
		}
	}
	groups := circleRows(candidates, s.ExpectedCount)
	if len(groups) != 1 {
		return bridge.TextBlock{}, fmt.Errorf("expected one complete row of %d circles; found %d", s.ExpectedCount, len(groups))
	}
	b := groups[0][index]
	return bridge.TextBlock{Text: fmt.Sprintf("circle row index %d of %d", index, s.ExpectedCount), Confidence: 1, X: b.Min.X, Y: b.Min.Y, W: b.Dx(), H: b.Dy()}, nil
}

func circleRowIndex(s recipe.UISelector, value string) (int, error) {
	if s.IndexROI == "" {
		return 0, nil
	}
	value = strings.TrimSpace(value)
	if len(value) == 0 || len(value) > 20 {
		return 0, fmt.Errorf("circle index needs a current nonnegative ASCII integer")
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("circle index needs a current nonnegative ASCII integer")
		}
	}
	index, err := strconv.ParseUint(value, 10, 64)
	if err != nil || index >= uint64(s.ExpectedCount) {
		return 0, fmt.Errorf("circle index is outside the observed row")
	}
	return int(index), nil
}

func circleRows(boxes []image.Rectangle, count int) [][]image.Rectangle {
	centerY := func(b image.Rectangle) float64 { return float64(b.Min.Y+b.Max.Y) / 2 }
	radius := func(b image.Rectangle) float64 { return float64(b.Dx()+b.Dy()) / 4 }
	related := func(a, b image.Rectangle) bool {
		ra, rb := radius(a), radius(b)
		return math.Abs(ra-rb) <= .1*math.Max(ra, rb) && math.Abs(centerY(a)-centerY(b)) <= .5*math.Min(ra, rb)
	}
	seen := make([]bool, len(boxes))
	var rows [][]image.Rectangle
	for i := range boxes {
		if seen[i] {
			continue
		}
		seen[i] = true
		queue := []int{i}
		var group []image.Rectangle
		for len(queue) > 0 {
			j := queue[0]
			queue = queue[1:]
			group = append(group, boxes[j])
			for k := range boxes {
				if !seen[k] && related(boxes[j], boxes[k]) {
					seen[k] = true
					queue = append(queue, k)
				}
			}
		}
		if len(group) != count {
			continue
		}
		sort.Slice(group, func(i, j int) bool { return group[i].Min.X < group[j].Min.X })
		minR, maxR, minY, maxY := math.Inf(1), 0., math.Inf(1), math.Inf(-1)
		minGap, maxGap := math.Inf(1), 0.
		for i, b := range group {
			r, y := radius(b), centerY(b)
			minR, maxR, minY, maxY = math.Min(minR, r), math.Max(maxR, r), math.Min(minY, y), math.Max(maxY, y)
			if i > 0 {
				prev := group[i-1]
				gap := float64(b.Min.X+b.Max.X-prev.Min.X-prev.Max.X) / 2
				minGap, maxGap = math.Min(minGap, gap), math.Max(maxGap, gap)
			}
		}
		if maxR/minR <= 1.2 && maxY-minY <= .5*minR && minGap > 2.1*maxR && maxGap/minGap <= 1.25 {
			rows = append(rows, group)
		}
	}
	return rows
}
