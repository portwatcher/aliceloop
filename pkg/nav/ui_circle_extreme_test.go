package nav

import (
	"image"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func rightmostCircleFixture() ([]bridge.TextBlock, []image.Rectangle, recipe.UISelector) {
	blocks, boxes, s := circleRowFixture()
	boxes = append(boxes, boxes[3].Add(image.Pt(400, 0)))
	s.Order, s.Group, s.ExpectedCount, s.IndexROI = "rightmost", "aligned_peers", 5, ""
	return blocks, boxes, s
}

func TestCircleSelectionRejectsWrongEntryPoint(t *testing.T) {
	blocks, boxes, rightmost := rightmostCircleFixture()
	if b, err := TextControlRow(blocks, boxes, nil, rightmost, ""); err == nil {
		t.Fatalf("row entry accepted rightmost selector: %+v", b)
	}
	_, _, leftmost := circleRowFixture()
	if b, err := TextRightmostControl(blocks, boxes, nil, leftmost); err == nil {
		t.Fatalf("rightmost entry accepted row selector: %+v", b)
	}
}

func TestRightmostCircleUsesCompletePeersNotFarthestDecoration(t *testing.T) {
	blocks, boxes, s := rightmostCircleFixture()
	want := boxes[4]
	boxes = append(boxes, image.Rect(900, 92, 916, 108)) // farther but not a peer
	for i, j := 0, len(boxes)-1; i < j; i, j = i+1, j-1 {
		boxes[i], boxes[j] = boxes[j], boxes[i]
	}
	b, err := TextRightmostControl(blocks, boxes, nil, s)
	if err != nil || b.Text != "rightmost circle" || image.Rect(b.X, b.Y, b.X+b.W, b.Y+b.H) != want {
		t.Fatalf("selected %+v instead of peer endpoint %v: %v", b, want, err)
	}
}

func TestRightmostCircleRejectsMissingExtraDriftingAndAmbiguousPeers(t *testing.T) {
	for _, mode := range []string{"missing endpoint", "extra peer", "two same-row groups", "two rows", "duplicate", "overlap", "height drift", "size drift", "same x other row", "near x other size", "inside card", "text glyph", "wrong page", "duplicate boundary", "reversed boundaries", "invalid circle", "invalid card", "overflow"} {
		t.Run(mode, func(t *testing.T) {
			blocks, boxes, s := rightmostCircleFixture()
			var cards []image.Rectangle
			switch mode {
			case "missing endpoint":
				boxes = boxes[:4]
			case "extra peer":
				boxes = append(boxes, boxes[4].Add(image.Pt(100, 0)))
			case "two same-row groups", "two rows":
				offset := image.Pt(1200, 0)
				if mode == "two rows" {
					offset = image.Pt(0, 100)
				}
				for _, b := range append([]image.Rectangle(nil), boxes...) {
					boxes = append(boxes, b.Add(offset))
				}
			case "duplicate":
				boxes = append(boxes, boxes[4])
			case "overlap":
				boxes[4] = boxes[3].Add(image.Pt(5, 0))
			case "height drift":
				for i := range boxes {
					boxes[i] = boxes[i].Add(image.Pt(0, 4*i))
				}
			case "size drift":
				for i := range boxes {
					boxes[i] = boxes[i].Inset(-2 * i)
				}
			case "same x other row":
				boxes = append(boxes, boxes[4].Add(image.Pt(0, 100)))
			case "near x other size":
				boxes = append(boxes, boxes[4].Inset(10).Add(image.Pt(20, 80)))
			case "inside card":
				cards = append(cards, boxes[4].Inset(-5))
			case "text glyph":
				b := boxes[4]
				blocks = append(blocks, bridge.TextBlock{Text: "O", Confidence: 1, X: b.Min.X, Y: b.Min.Y, W: b.Dx(), H: b.Dy()})
			case "wrong page":
				blocks[0].Text = "Other"
			case "duplicate boundary":
				blocks = append(blocks, blocks[0])
			case "reversed boundaries":
				blocks[0].Y, blocks[1].Y = blocks[1].Y, blocks[0].Y
			case "invalid circle":
				boxes = append(boxes, image.Rectangle{})
			case "invalid card":
				cards = append(cards, image.Rectangle{})
			case "overflow":
				for len(boxes) <= 2048 {
					boxes = append(boxes, boxes[0])
				}
			}
			if b, err := TextRightmostControl(blocks, boxes, cards, s); err == nil {
				t.Fatalf("unsafe selection: %+v", b)
			}
		})
	}
}

func TestRightmostCircleConfiguredCountScaleAndIrregularGaps(t *testing.T) {
	for _, count := range []int{2, 3, 7, 32} {
		for _, scale := range []int{1, 4} {
			blocks, _, s := rightmostCircleFixture()
			blocks[0].Y, blocks[1].Y = 0, 2000*scale
			s.ExpectedCount = count
			var boxes []image.Rectangle
			x := 10000
			for i := 0; i < count; i++ {
				x += (80 + i*35) * scale
				boxes = append(boxes, image.Rect(x, 100*scale, x+40*scale, 140*scale))
			}
			b, err := TextRightmostControl(blocks, boxes, nil, s)
			if err != nil || b.X != boxes[count-1].Min.X {
				t.Fatalf("count=%d scale=%d selected=%+v err=%v", count, scale, b, err)
			}
		}
	}
}
