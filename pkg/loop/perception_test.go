package loop

import (
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

func TestMovingCardsKeepTheirOwnProgress(t *testing.T) {
	for _, shift := range []int{0, -250, 180} {
		blocks := []bridge.TextBlock{
			{Text: "进度：0/1", X: 560 + shift, Confidence: 1},
			{Text: "品尝1次咖啡", X: 545 + shift, Confidence: 1},
			{Text: "前往", X: 600 + shift, Confidence: 1},
			{Text: "进度：1/1", X: 770 + shift, Confidence: 1},
			{Text: "开启今日录像店经营", X: 755 + shift, Confidence: 1},
		}
		text, selected := anchoredColumn(blocks, "咖啡", .06, 1280)
		if !strings.Contains(text, "0/1") || strings.Contains(text, "1/1") || len(selected) != 3 {
			t.Fatalf("mixed neighboring cards: %q %v", text, selected)
		}
	}
	text, blocks := anchoredColumn([]bridge.TextBlock{{Text: "进度：1/1", X: 10}}, "missing", .06, 1280)
	if text != "" || len(blocks) != 0 {
		t.Fatal("missing anchor reused unrelated progress")
	}
}

func TestBatteryPatternDiscardsIconAndAmbiguousReadings(t *testing.T) {
	for _, sample := range []struct{ raw, want string }{
		{"4 39/40", "39/40"}, {"178/ 100", "178/ 100"}, {"0/40", "0/40"},
		{"S 24", ""}, {"39", ""}, {"79/100 39/40", ""},
	} {
		got, err := extractOCRText(sample.raw, `\d+\s*/\s*\d+`, 0)
		if err != nil || got != sample.want {
			t.Fatalf("%q: got %q err=%v", sample.raw, got, err)
		}
	}
}
