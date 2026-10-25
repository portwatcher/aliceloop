package nav

import (
	"image"
	"testing"
)

func TestTextControlRowSeparatesDistantAlignedControls(t *testing.T) {
	for _, side := range []string{"left", "right", "both", "partial other row"} {
		t.Run(side, func(t *testing.T) {
			blocks, row, s := circleRowFixture()
			boxes := append([]image.Rectangle(nil), row...)
			if side == "left" || side == "both" {
				boxes = append(boxes, row[0].Add(image.Pt(-400, 0)))
			}
			if side != "left" {
				boxes = append(boxes, row[3].Add(image.Pt(400, 0)))
			}
			if side == "partial other row" {
				boxes = append(boxes, row[3].Add(image.Pt(480, 0)), row[3].Add(image.Pt(560, 0)))
			}
			// Candidate order from the detector must not select a different row.
			for i, j := 0, len(boxes)-1; i < j; i, j = i+1, j-1 {
				boxes[i], boxes[j] = boxes[j], boxes[i]
			}
			b, err := TextControlRow(blocks, boxes, nil, s, "2")
			if err != nil || b.X != row[2].Min.X {
				t.Fatalf("distant control should not join row: selected=%+v err=%v", b, err)
			}
		})
	}
}

func TestTextControlRowNeverTruncatesAnExtendedOrAmbiguousRow(t *testing.T) {
	for _, mode := range []string{"extra left", "extra right", "extra both", "tolerant extension", "two groups", "duplicate endpoint", "overlapping endpoint"} {
		t.Run(mode, func(t *testing.T) {
			blocks, row, s := circleRowFixture()
			boxes := append([]image.Rectangle(nil), row...)
			switch mode {
			case "extra left":
				boxes = append(boxes, row[0].Add(image.Pt(-80, 0)))
			case "extra right":
				boxes = append(boxes, row[3].Add(image.Pt(80, 0)))
			case "extra both":
				boxes = append(boxes, row[0].Add(image.Pt(-80, 0)), row[3].Add(image.Pt(80, 0)))
			case "tolerant extension":
				boxes = append(boxes, row[3].Add(image.Pt(96, 0)))
			case "two groups":
				for _, b := range row {
					boxes = append(boxes, b.Add(image.Pt(700, 0)))
				}
			case "duplicate endpoint":
				boxes = append(boxes, row[0])
			case "overlapping endpoint":
				boxes = append(boxes, row[0].Add(image.Pt(-5, 0)))
			}
			if b, err := TextControlRow(blocks, boxes, nil, s, "0"); err == nil {
				t.Fatalf("ambiguous/incomplete window selected: %+v", b)
			}
		})
	}
}

func TestCircleRowTwoControlsHaveNoArbitraryMaximumGap(t *testing.T) {
	for _, gap := range []int{50, 500, 50000} {
		blocks, boxes, s := circleRowFixture()
		s.ExpectedCount = 2
		boxes = []image.Rectangle{boxes[0], boxes[0].Add(image.Pt(gap, 0))}
		if b, err := TextControlRow(blocks, boxes, nil, s, "1"); err != nil || b.X != boxes[1].Min.X {
			t.Fatalf("gap %d: %+v %v", gap, b, err)
		}
		boxes = append(boxes, boxes[1].Add(image.Pt(gap, 0)))
		if b, err := TextControlRow(blocks, boxes, nil, s, "0"); err == nil {
			t.Fatalf("three-member row truncated at gap %d: %+v", gap, b)
		}
	}
}

func TestCircleRowsUseConfiguredCountAndObservedScale(t *testing.T) {
	for _, count := range []int{3, 4, 7, 32} {
		for _, scale := range []int{1, 3} {
			var boxes []image.Rectangle
			for i := 0; i < count; i++ {
				x := 10000 + i*80*scale
				boxes = append(boxes, image.Rect(x, 2000, x+40*scale, 2000+40*scale))
			}
			boxes = append(boxes, boxes[count-1].Add(image.Pt((count+1)*80*scale, 0)))
			rows := circleRows(boxes, count)
			if len(rows) != 1 || len(rows[0]) != count || rows[0][0] != boxes[0] {
				t.Fatalf("count=%d scale=%d rows=%v", count, scale, rows)
			}
		}
	}
}
