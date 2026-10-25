package decider

import (
	"context"
	"fmt"
	"math"
	"sort"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type ScoredChoice struct {
	ChoiceID    string  `json:"choice_id"`
	Probability float64 `json:"probability"`
	Reason      string  `json:"reason,omitempty"`
}
type Decider interface {
	Name() string
	RankChoices(context.Context, string, string, []recipe.Choice) ([]ScoredChoice, error)
}

// VisualDecider optionally consumes the same frame as the tactical state.
type VisualDecider interface {
	RankVisualChoices(context.Context, string, string, []recipe.Choice, []byte) ([]ScoredChoice, error)
}

// GuardCompetitor allows matching ordinary guards to compete while keeping
// reflexes and observed completion deterministic.
type GuardCompetitor interface{ CompeteGuards() bool }

func Normalize(scores []ScoredChoice, choices []recipe.Choice) ([]ScoredChoice, error) {
	valid := map[string]bool{}
	for _, c := range choices {
		valid[c.ID] = true
	}
	seen := map[string]bool{}
	sum := 0.0
	for _, s := range scores {
		if !valid[s.ChoiceID] || seen[s.ChoiceID] || math.IsNaN(s.Probability) || math.IsInf(s.Probability, 0) || s.Probability < 0 {
			return nil, fmt.Errorf("invalid choice distribution")
		}
		seen[s.ChoiceID] = true
		sum += s.Probability
	}
	if sum <= 0 || math.IsInf(sum, 0) {
		return nil, fmt.Errorf("empty probability mass")
	}
	out := append([]ScoredChoice(nil), scores...)
	for _, c := range choices {
		if !seen[c.ID] {
			out = append(out, ScoredChoice{ChoiceID: c.ID})
		}
	}
	for i := range out {
		out[i].Probability /= sum
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Probability > out[j].Probability })
	return out, nil
}
func Softmax(values []float64) []float64 {
	out := make([]float64, len(values))
	max := math.Inf(-1)
	for _, v := range values {
		if v > max {
			max = v
		}
	}
	sum := 0.0
	for i, v := range values {
		out[i] = math.Exp(v - max)
		sum += out[i]
	}
	for i := range out {
		out[i] /= sum
	}
	return out
}

type Fallback struct {
	Primary Decider
	OnError func(error)
}

func (f Fallback) Name() string {
	if f.Primary == nil {
		return "heuristic"
	}
	return f.Primary.Name() + " + heuristic"
}
func (f Fallback) RankChoices(ctx context.Context, state, rules string, choices []recipe.Choice) ([]ScoredChoice, error) {
	return f.RankVisualChoices(ctx, state, rules, choices, nil)
}
func (f Fallback) CompeteGuards() bool {
	d, ok := f.Primary.(GuardCompetitor)
	return ok && d.CompeteGuards()
}
func (f Fallback) RankVisualChoices(ctx context.Context, state, rules string, choices []recipe.Choice, frame []byte) ([]ScoredChoice, error) {
	if f.Primary != nil {
		var r []ScoredChoice
		var e error
		if visual, ok := f.Primary.(VisualDecider); ok {
			r, e = visual.RankVisualChoices(ctx, state, rules, choices, frame)
		} else {
			r, e = f.Primary.RankChoices(ctx, state, rules, choices)
		}
		if e == nil {
			return r, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if f.OnError != nil {
			f.OnError(e)
		}
		// Matching guarded actions may have custom IDs the heuristic cannot
		// interpret. Preserve the legacy ordered-trigger fallback on API failure.
		if f.CompeteGuards() && len(choices) > 0 && choices[0].When != nil {
			return []ScoredChoice{{ChoiceID: choices[0].ID, Probability: 1, Reason: "ordered guard fallback"}}, nil
		}
	}
	return (RuleHeuristicDecider{}).RankChoices(ctx, state, rules, choices)
}
