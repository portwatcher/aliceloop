package loop

import (
	"fmt"
	"image"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// textBelowAnchor uses only current boxes. The anchor must exactly match
// after case/whitespace normalization, and there must be a positive vertical
// gap between its bottom and the target's top. No nearest/first fallback exists.
func textBelowAnchor(text, anchor string, blocks []bridge.TextBlock, bounds image.Rectangle) (bridge.TextBlock, error) {
	normalize := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	want := normalize(anchor)
	var anchors []bridge.TextBlock
	for _, b := range blocks {
		if normalize(b.Text) == want {
			// Normalize only the exact anchor matches; the generic uniqueness
			// check then keeps its bounds/duplicate validation unchanged.
			b.Text = want
			anchors = append(anchors, b)
		}
	}
	a, err := uniqueTextBlock(want, anchors, bounds)
	if err != nil {
		return bridge.TextBlock{}, fmt.Errorf("text_relation anchor: %w", err)
	}
	needle := strings.ToLower(strings.TrimSpace(text))
	var below []bridge.TextBlock
	for _, b := range blocks {
		if needle == "" || !strings.Contains(strings.ToLower(strings.TrimSpace(b.Text)), needle) {
			continue
		}
		// Validate matching candidates before geometry filtering; malformed
		// boxes must not disappear and turn ambiguity into an authorized tap.
		if _, err := uniqueTextBlock(text, []bridge.TextBlock{b}, bounds); err != nil {
			return bridge.TextBlock{}, err
		}
		if b.Y > a.Y+a.H {
			below = append(below, b)
		}
	}
	return uniqueTextBlock(text, below, bounds)
}
