package loop

import (
	"image"
	"math"
	"sort"
	"strings"
	"unicode"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// uiScreen is a set of text anchors, not a pixel hash: animated scenery,
// selection highlights and low-confidence OCR speckles must not reset a stop.
// Positions are relative to frame size and compared within text-height slack.
type uiScreen []uiAnchor
type uiAnchor struct {
	text, numbers, letters string
	x, y, heightX, heightY float64
	weight, confidence     float64
	occurrences            int
}

func (e *Engine) observeUIProgress(blocks []bridge.TextBlock) {
	if e.esc.usesScreen {
		if e.ui.otherHash != "" && e.ui.otherHash != e.esc.currentOtherHash {
			e.ui.repeats = 0
		}
		e.ui.otherHash = e.esc.currentOtherHash
	}
	var size image.Point
	if e.Runner != nil {
		size = e.Runner.FrameSize
	}
	next := stableUIScreen(blocks, size)
	if len(e.ui.screen) == 0 {
		if len(next) > 0 {
			// The first trustworthy page after a blank loading frame supplies
			// new evidence; don't stop before trying its now-visible path.
			e.ui.repeats = 0
		}
		e.ui.screen = next
		return
	}
	if !sameUIScreen(e.ui.screen, next) {
		e.ui.repeats = 0
		e.ui.screen = next
	}
	// Keep the page's first signature rather than following accumulated drift.
}

func stableUIScreen(blocks []bridge.TextBlock, size image.Point) uiScreen {
	var heights []int
	if size.X <= 0 || size.Y <= 0 {
		// Unit-test/embedded callers may not have a Runner. Actual runs always
		// supply captured frame dimensions; this fallback uses pixel positions.
		size = image.Pt(1, 1)
	}
	for _, b := range blocks {
		if b.Confidence >= .8 && b.Confidence <= 1 && b.W > 0 && b.H > 0 {
			heights = append(heights, b.H)
		}
	}
	if len(heights) == 0 {
		return nil
	}
	sort.Ints(heights)
	minHeight := math.Max(3, float64(heights[len(heights)/2])*.45)
	counts := map[string]int{}
	var out uiScreen
	for _, b := range blocks {
		if !(b.Confidence >= .8 && b.Confidence <= 1) || b.W <= 0 || float64(b.H) < minHeight {
			continue
		}
		text, letters, numbers := uiTextParts(b.Text)
		length := len([]rune(text))
		if length < 2 && (numbers == "" || b.Confidence < .95) {
			continue
		}
		if text == "" {
			continue
		}
		weight := math.Min(8, float64(len([]rune(letters))))
		if weight < 2 {
			weight = 1
		}
		out = append(out, uiAnchor{text: text, letters: letters, numbers: numbers,
			x: float64(b.X) / float64(size.X), y: float64(b.Y+b.H/2) / float64(size.Y),
			heightX: float64(b.H) / float64(size.X), heightY: float64(b.H) / float64(size.Y),
			weight: weight, confidence: b.Confidence})
		counts[text]++
	}
	for i := range out {
		out[i].occurrences = counts[out[i].text]
		// A grid of repeated item counts must not outweigh the page's labels.
		out[i].weight /= float64(counts[out[i].text])
	}
	return out
}

func uiTextParts(text string) (string, string, string) {
	var normalized, letters, numbers strings.Builder
	runes := []rune(strings.ToLower(text))
	for i, r := range runes {
		switch {
		case unicode.IsLetter(r):
			normalized.WriteRune(r)
			letters.WriteRune(r)
		case unicode.IsDigit(r):
			normalized.WriteRune(r)
			numbers.WriteRune(r)
		case (r == '.' || r == '/' || r == '%') && i > 0 && unicode.IsDigit(runes[i-1]):
			normalized.WriteRune(r)
			numbers.WriteRune(r)
		}
	}
	return normalized.String(), letters.String(), numbers.String()
}

func uiAnchorsNear(a, b uiAnchor) bool {
	return math.Abs(a.x-b.x) <= .4*math.Max(a.heightX, b.heightX) &&
		math.Abs(a.y-b.y) <= .4*math.Max(a.heightY, b.heightY)
}

func sameUIScreen(before, after uiScreen) bool {
	// A first trustworthy page after a blank frame is new evidence, including
	// for generic escalation, which runs before UI action selection.
	if len(before) == 0 {
		return len(after) == 0
	}
	// An OCR dropout cannot prove progress. Retain the stop count while it is
	// unreliable; a later trustworthy page can still demonstrate a transition.
	if len(after) == 0 {
		return true
	}
	matched := make([]bool, len(after))
	var same, total float64
	for _, a := range before {
		total += a.weight
	}
	for _, b := range after {
		total += b.weight
	}
	for _, a := range before {
		for j, b := range after {
			if matched[j] || !uiAnchorsNear(a, b) {
				continue
			}
			// A distinct, high-confidence quantity at the same position can be
			// actual progress even when every surrounding label stays unchanged.
			// Repeated inventory numbers are not independent progress signals.
			if a.occurrences == 1 && b.occurrences == 1 && a.confidence >= .95 && b.confidence >= .95 &&
				a.letters == b.letters && a.numbers != "" && b.numbers != "" && a.numbers != b.numbers {
				return false
			}
			if !uiAnchorTextEqual(a, b) {
				continue
			}
			matched[j] = true
			same += a.weight + b.weight
			break
		}
	}
	return total > 0 && same/total >= .88
}

func uiAnchorTextEqual(a, b uiAnchor) bool {
	if a.text == b.text {
		return true
	}
	// One substituted OCR character in a long label is harmless. Numbers stay
	// exact so the tolerance does not hide a changed counter or quantity.
	if a.numbers != b.numbers {
		return false
	}
	x, y := []rune(a.text), []rune(b.text)
	if len(x) < 6 || len(x) != len(y) {
		return false
	}
	difference := 0
	for i := range x {
		if x[i] != y[i] {
			difference++
		}
	}
	return difference <= 1
}
