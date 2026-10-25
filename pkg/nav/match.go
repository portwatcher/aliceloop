package nav

import (
	"fmt"
	"math"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// NearestMatch selects a detected box by distance to a separately detected
// anchor. Confidence has already admitted the candidates; it must not override
// distance. A relative gap between the two closest distances rejects ambiguity
// independently of the captured resolution.
func NearestMatch(candidates []bridge.TextBlock, anchor bridge.TextBlock, gap float64) (bridge.TextBlock, error) {
	if anchor.W <= 0 || anchor.H <= 0 || math.IsNaN(gap) || math.IsInf(gap, 0) || gap < 0 || gap > 1 {
		return bridge.TextBlock{}, fmt.Errorf("invalid match anchor or distance gap")
	}
	best, second := math.Inf(1), math.Inf(1)
	var chosen bridge.TextBlock
	a := center(anchor)
	for _, candidate := range candidates {
		if candidate.W <= 0 || candidate.H <= 0 {
			return bridge.TextBlock{}, fmt.Errorf("invalid detected match bounds")
		}
		b := center(candidate)
		distance := math.Hypot(b.X-a.X, b.Y-a.Y)
		if distance < best {
			second, best, chosen = best, distance, candidate
		} else if distance < second {
			second = distance
		}
	}
	if math.IsInf(best, 1) {
		return bridge.TextBlock{}, fmt.Errorf("no detected target matches")
	}
	if !math.IsInf(second, 1) && (second == best || second-best < gap*second) {
		return bridge.TextBlock{}, fmt.Errorf("nearest detected target is ambiguous (distances %.1f and %.1f)", best, second)
	}
	return chosen, nil
}
