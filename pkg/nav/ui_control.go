package nav

import (
	"fmt"
	"image"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// TextAdjacentControl resolves textual section/row relations first, then
// requires an independently observed framed control on the requested side.
// A missing label, tied row or ambiguous neighboring control fails closed.
func TextAdjacentControl(blocks []bridge.TextBlock, controls []image.Rectangle, s recipe.UISelector) (bridge.TextBlock, error) {
	if err := s.Validate(); err != nil {
		return bridge.TextBlock{}, err
	}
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
			return bridge.TextBlock{}, err
		}
		low = float64(b.Y + b.H)
	}
	if s.Above != "" {
		b, err := boundary(s.Above)
		if err != nil {
			return bridge.TextBlock{}, err
		}
		high = float64(b.Y)
	}
	if low >= high {
		return bridge.TextBlock{}, fmt.Errorf("text section boundaries are reversed")
	}
	pattern := regexp.MustCompile(s.AnchorPattern)
	var anchors []bridge.TextBlock
	for _, b := range blocks {
		if b.Confidence < .6 || b.W <= 0 || b.H <= 0 || float64(b.Y) < low || float64(b.Y+b.H) > high || !pattern.MatchString(strings.TrimSpace(b.Text)) {
			continue
		}
		anchors = append(anchors, b)
	}
	if len(anchors) == 0 {
		return bridge.TextBlock{}, fmt.Errorf("no text anchor matches %q inside the visible section", s.AnchorPattern)
	}
	if s.Order == "" || s.Order == "unique" {
		if len(anchors) != 1 {
			return bridge.TextBlock{}, fmt.Errorf("text anchor is ambiguous: %d matches", len(anchors))
		}
	} else {
		sort.Slice(anchors, func(i, j int) bool {
			a, b := anchors[i].Y+anchors[i].H/2, anchors[j].Y+anchors[j].H/2
			if s.Order == "bottommost" {
				return a > b
			}
			return a < b
		})
		if len(anchors) > 1 {
			a, b := anchors[0], anchors[1]
			if math.Abs(float64(a.Y+a.H/2-b.Y-b.H/2)) <= float64(max(a.H, b.H))/2 {
				return bridge.TextBlock{}, fmt.Errorf("extreme text anchor row is ambiguous")
			}
		}
	}
	a := anchors[0]
	type candidate struct {
		box image.Rectangle
		gap int
	}
	var candidates []candidate
	cy := a.Y + a.H/2
	for _, b := range controls {
		if b.Empty() || float64(b.Dx())/float64(b.Dy()) < .82 || float64(b.Dx())/float64(b.Dy()) > 1.22 {
			continue
		}
		if b.Dy() < a.H || b.Dy() > 8*a.H || cy < b.Min.Y+b.Dy()/6 || cy > b.Max.Y-b.Dy()/6 {
			continue
		}
		// A glyph can have four straight edges too. Reject boxes mostly
		// explained by recognized text; a small badge inside a card is fine.
		isText := false
		for _, text := range blocks {
			if text.Confidence < .6 {
				continue
			}
			overlap := b.Intersect(image.Rect(text.X, text.Y, text.X+text.W, text.Y+text.H))
			if float64(overlap.Dx()*overlap.Dy()) > .6*float64(b.Dx()*b.Dy()) {
				isText = true
				break
			}
		}
		if isText {
			continue
		}
		gap := a.X - b.Max.X
		if s.Adjacent == "right" {
			gap = b.Min.X - (a.X + a.W)
		}
		if gap < 0 || gap > 2*b.Dx() {
			continue
		}
		candidates = append(candidates, candidate{b, gap})
	}
	// Decorative rectangles inside a framed card are not separate sibling
	// controls. Prefer its observed outer boundary before testing ambiguity.
	var outer []candidate
	for i, c := range candidates {
		contained := false
		for j, d := range candidates {
			if i != j && c.box != d.box && c.box.In(d.box) {
				contained = true
				break
			}
		}
		if !contained {
			outer = append(outer, c)
		}
	}
	if len(outer) == 0 {
		return bridge.TextBlock{}, fmt.Errorf("no closed square control %s of text %q", s.Adjacent, a.Text)
	}
	sort.Slice(outer, func(i, j int) bool { return outer[i].gap < outer[j].gap })
	if len(outer) > 1 && outer[1].gap-outer[0].gap < max(outer[0].box.Dx(), outer[1].box.Dx())/2 {
		return bridge.TextBlock{}, fmt.Errorf("adjacent controls for text %q are ambiguous", a.Text)
	}
	b := outer[0].box
	return bridge.TextBlock{Text: fmt.Sprintf("square %s of %s", s.Adjacent, a.Text), Confidence: 1, X: b.Min.X, Y: b.Min.Y, W: b.Dx(), H: b.Dy()}, nil
}
