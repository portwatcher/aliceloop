package nav

import (
	"image"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func circleRowFixture() ([]bridge.TextBlock, []image.Rectangle, recipe.UISelector) {
	blocks := []bridge.TextBlock{{Text: "Rewards", Confidence: 1, X: 50, Y: 20, W: 100, H: 20}, {Text: "Balance", Confidence: 1, X: 50, Y: 280, W: 100, H: 20}}
	var boxes []image.Rectangle
	for i := 0; i < 4; i++ {
		boxes = append(boxes, image.Rect(50+80*i, 80, 90+80*i, 120))
	}
	return blocks, boxes, recipe.UISelector{Shape: "circle", Below: "Rewards", Above: "Balance", Order: "leftmost", ExpectedCount: 4, IndexROI: "claimed"}
}

func TestTextControlRowUsesCompleteUniqueRow(t *testing.T) {
	blocks, boxes, s := circleRowFixture()
	// Different sized unrelated controls in the same text section are not a
	// reason to guess a subset; only the unique complete regular row qualifies.
	withCurrency := append(append([]image.Rectangle(nil), boxes...), image.Rect(450, 165, 520, 235))
	for i, value := range []string{"0", "01", " 2 ", "3"} {
		b, err := TextControlRow(blocks, withCurrency, nil, s, value)
		if err != nil || b.X != boxes[i].Min.X {
			t.Fatalf("index %q: %+v %v", value, b, err)
		}
	}
	s.IndexROI = ""
	if b, err := TextControlRow(blocks, boxes, nil, s, "garbage"); err != nil || b.X != boxes[0].Min.X {
		t.Fatalf("omitted index should select first: %+v %v", b, err)
	}
}

func TestTextControlRowRejectsIncompleteAmbiguousAndInvalidRows(t *testing.T) {
	for _, mode := range []string{"missing", "fifth", "duplicate row", "duplicate detection", "unequal spacing", "unequal size", "misaligned", "wrong page", "ambiguous boundary", "reversed boundaries", "inside cards", "text glyphs", "overflow"} {
		t.Run(mode, func(t *testing.T) {
			blocks, boxes, s := circleRowFixture()
			var squares []image.Rectangle
			switch mode {
			case "missing":
				boxes = boxes[:3]
			case "fifth":
				boxes = append(boxes, image.Rect(370, 80, 410, 120))
			case "duplicate row":
				for _, b := range append([]image.Rectangle(nil), boxes...) {
					boxes = append(boxes, b.Add(image.Pt(0, 100)))
				}
			case "duplicate detection":
				boxes = append(boxes, boxes[0])
			case "unequal spacing":
				boxes[3] = boxes[3].Add(image.Pt(50, 0))
			case "unequal size":
				boxes[3] = boxes[3].Inset(-10)
			case "misaligned":
				boxes[3] = boxes[3].Add(image.Pt(0, 20))
			case "wrong page":
				blocks[0].Text = "Other page"
			case "ambiguous boundary":
				blocks = append(blocks, blocks[0])
			case "reversed boundaries":
				blocks[0].Y, blocks[1].Y = blocks[1].Y, blocks[0].Y
			case "inside cards":
				squares = append(squares, boxes[0].Inset(-5))
			case "text glyphs":
				b := boxes[0]
				blocks = append(blocks, bridge.TextBlock{Text: "O", Confidence: 1, X: b.Min.X, Y: b.Min.Y, W: b.Dx(), H: b.Dy()})
			case "overflow":
				boxes = make([]image.Rectangle, 2049)
			}
			if b, err := TextControlRow(blocks, boxes, squares, s, "0"); err == nil {
				t.Fatalf("unsafe selection: %+v", b)
			}
		})
	}
}

func TestTextControlRowRejectsInvalidIndex(t *testing.T) {
	blocks, boxes, s := circleRowFixture()
	for _, value := range []string{"", " ", "-1", "+1", "1.0", "1/4", "1 reward", "１", "NaN", "4", "18446744073709551615", "18446744073709551616", strings.Repeat("0", 21)} {
		if b, err := TextControlRow(blocks, boxes, nil, s, value); err == nil {
			t.Fatalf("invalid %q selected %+v", value, b)
		}
	}
}
