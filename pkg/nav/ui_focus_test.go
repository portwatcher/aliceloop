package nav

import (
	"image"
	"math"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

func TestUIFocusRowsUseSameColumnAndLocalGroup(t *testing.T) {
	selected := bridge.TextBlock{Text: "Talk", Confidence: 1, X: 120, Y: 200, W: 45, H: 20}
	target := bridge.TextBlock{Text: "Craft", Confidence: 1, X: 120, Y: 240, W: 60, H: 20}
	distant := target
	distant.Y = 20
	blocks := []bridge.TextBlock{selected, distant, target}
	rows := KeyHintRows(blocks, image.Rect(40, 200, 62, 220))
	group, err := UIFocusGroup(blocks, selected, "Craft")
	if len(rows) != 1 || rows[0] != selected || err != nil || len(group) != 2 || group[1] != target {
		t.Fatalf("rows=%v group=%v error=%v", rows, group, err)
	}
	for _, mode := range []string{"distant target", "duplicate target", "overlap", "low confidence", "NaN", "wrong column"} {
		b := []bridge.TextBlock{selected, target}
		switch mode {
		case "distant target":
			b[1] = distant
		case "duplicate target":
			another := target
			another.Y += 40
			b = append(b, another)
		case "overlap":
			b[1].Y = selected.Y + 10
		case "low confidence":
			b[1].Confidence = .7
		case "NaN":
			b[1].Confidence = math.NaN()
		case "wrong column":
			b[1].X += 100
		}
		if got, err := UIFocusGroup(b, selected, "Craft"); err == nil {
			t.Fatalf("accepted %s: %v", mode, got)
		}
	}
	selected.Confidence = math.NaN()
	if len(KeyHintRows([]bridge.TextBlock{selected}, image.Rect(40, 200, 62, 220))) != 0 {
		t.Fatal("NaN confidence accepted")
	}
}
