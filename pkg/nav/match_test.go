package nav

import (
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

func TestNearestMatchUsesDistanceAndRejectsAmbiguity(t *testing.T) {
	for _, scale := range []int{1, 2, 3} {
		box := func(x, y int, score float64) bridge.TextBlock {
			return bridge.TextBlock{X: x * scale, Y: y * scale, W: 10 * scale, H: 10 * scale, Confidence: score}
		}
		anchor := box(30, 40, 1)
		near, far := box(40, 40, .94), box(100, 40, 1)
		got, err := NearestMatch([]bridge.TextBlock{far, near}, anchor, .1)
		if err != nil || got != near {
			t.Fatalf("scale %d: got=%+v err=%v", scale, got, err)
		}
		for _, candidates := range [][]bridge.TextBlock{
			nil,
			{near, box(20, 40, 1)},             // Equidistant on opposite sides.
			{box(80, 40, 1), box(82, 40, .99)}, // Insufficient relative gap.
		} {
			if _, err := NearestMatch(candidates, anchor, .1); err == nil {
				t.Fatalf("accepted missing/ambiguous target at scale %d: %+v", scale, candidates)
			}
		}
	}
}
