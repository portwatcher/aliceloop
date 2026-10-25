package nav

import (
	"fmt"
	"image"
	"math"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// TextRightmostControl selects the right endpoint of one complete aligned peer
// group. Every same-size/same-height component is retained before its exact
// count and overall consistency are checked; spacing need not be regular.
// Decorations of a different size or height cannot replace a missing peer.
func TextRightmostControl(blocks []bridge.TextBlock, circles, squares []image.Rectangle, s recipe.UISelector) (bridge.TextBlock, error) {
	if err := s.Validate(); err != nil {
		return bridge.TextBlock{}, err
	}
	if s.Shape != "circle" || s.Order != "rightmost" || s.Group != "aligned_peers" {
		return bridge.TextBlock{}, fmt.Errorf("rightmost circle requires an explicit aligned peer group")
	}
	for _, boxes := range [][]image.Rectangle{circles, squares} {
		for _, b := range boxes {
			if b.Empty() {
				return bridge.TextBlock{}, fmt.Errorf("invalid circle or card bounds")
			}
		}
	}
	candidates, err := circleSectionCandidates(blocks, circles, squares, s)
	if err != nil {
		return bridge.TextBlock{}, err
	}
	var eligible [][]image.Rectangle
	for _, group := range alignedCircleComponents(candidates) {
		if len(group) == s.ExpectedCount && consistentCirclePeers(group) && !overlappingCircles(group) {
			eligible = append(eligible, group)
		}
	}
	if len(eligible) != 1 {
		return bridge.TextBlock{}, fmt.Errorf("expected one complete aligned group of %d circles; found %d", s.ExpectedCount, len(eligible))
	}
	group := eligible[0]
	b := group[len(group)-1]
	// A second row near the same horizontal endpoint is not an ordering
	// decision. Reject even when the other circle belongs to no complete group.
	for _, other := range candidates {
		if other == b {
			continue
		}
		if other.Min.X < b.Max.X && other.Max.X > b.Min.X {
			return bridge.TextBlock{}, fmt.Errorf("rightmost circle has an ambiguous horizontal endpoint")
		}
	}
	return bridge.TextBlock{Text: "rightmost circle", Confidence: 1, X: b.Min.X, Y: b.Min.Y, W: b.Dx(), H: b.Dy()}, nil
}

// Pairwise component connectivity alone permits gradual size/height drift.
// The whole group must also satisfy the existing row consistency bounds.
func consistentCirclePeers(group []image.Rectangle) bool {
	minR, maxR, minY, maxY := math.Inf(1), 0., math.Inf(1), math.Inf(-1)
	for _, b := range group {
		r, y := float64(b.Dx()+b.Dy())/4, float64(b.Min.Y+b.Max.Y)/2
		minR, maxR, minY, maxY = math.Min(minR, r), math.Max(maxR, r), math.Min(minY, y), math.Max(maxY, y)
	}
	return len(group) >= 2 && maxR/minR <= 1.2 && maxY-minY <= .5*minR
}
