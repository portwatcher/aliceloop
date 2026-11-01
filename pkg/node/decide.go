package node

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/portwatcher/aliceloop/pkg/nav"

	"github.com/portwatcher/aliceloop/pkg/decider"
)

// DecideParams is AliceDecide: an optional recognition that chooses one of
// several next candidates. Every candidate's own recognition runs on the
// frame; zero eligible misses, exactly one is chosen locally, and only two
// or more reach the decider. The adapter then narrows the node's next list
// to the choice. A pipeline whose candidates are mutually exclusive never
// calls a model, so daily runs stay at $0 once the data exists.
//
// Eligibility only says a candidate's label is on the frame, not that it is
// the way to go. A candidate marked Alternative is never chosen by elimination:
// alone it makes the node miss, as when an update rewords the wanted label and
// only the wrong door still reads as it did.
//
//	{"rules": "Prefer the domain with the higher drop rate.",
//	 "candidates": [{"node": "Domain.A", "description": "Enter domain A"},
//	                {"node": "Domain.B", "description": "Enter domain B"}]}
type DecideParams struct {
	Candidates []Candidate `json:"candidates"`
	Rules      string      `json:"rules,omitempty"`
}

// Candidate is a node of the recipe reachable from this decision.
type Candidate struct {
	Node        string `json:"node"`
	Description string `json:"description"`
	// Alternative is chosen only against another eligible candidate.
	Alternative bool `json:"alternative,omitempty"`
}

func (p DecideParams) Validate() error {
	if len(p.Candidates) < 2 || len(p.Candidates) > 26 {
		return fmt.Errorf("%s needs 2–26 candidates", Decide)
	}
	seen := map[string]bool{}
	for _, c := range p.Candidates {
		if c.Node == "" || c.Description == "" || seen[c.Node] {
			return fmt.Errorf("%s candidate needs a unique node and a description: %+v", Decide, c)
		}
		seen[c.Node] = true
	}
	return nil
}

// Decision records how a choice was made, for evidence.
type Decision struct {
	Eligible []string               `json:"eligible"`
	Chosen   string                 `json:"chosen,omitempty"`
	Ranked   bool                   `json:"ranked"`
	Scores   []decider.ScoredChoice `json:"scores,omitempty"`
	// Declined says why the only eligible candidate was not taken.
	Declined string `json:"declined,omitempty"`
}

// Choose evaluates eligibility on one frame and picks a candidate. The
// decider sees only eligible candidates and is not called for fewer than
// two; a nil decider means two or more eligible candidates are an error.
// frame gives that frame as a PNG for a decider that takes one, and is only
// asked when a question goes out.
func (p DecideParams) Choose(ctx context.Context, o Observer, d decider.Decider, state map[string]any, frame func() []byte) (Decision, error) {
	if err := p.Validate(); err != nil {
		return Decision{}, err
	}
	var eligible []nav.Choice
	var out Decision
	alternative := false
	for _, c := range p.Candidates {
		obs, err := o.Observe(c.Node)
		if err != nil {
			return out, fmt.Errorf("candidate %s: %w", c.Node, err)
		}
		if obs.Hit {
			eligible = append(eligible, nav.Choice{ID: c.Node, Description: c.Description})
			out.Eligible = append(out.Eligible, c.Node)
			alternative = c.Alternative
		}
	}
	switch len(eligible) {
	case 0:
		return out, nil
	case 1:
		if alternative {
			out.Declined = eligible[0].ID + " is an alternative and nothing else is eligible"
			return out, nil
		}
		out.Chosen = eligible[0].ID
		return out, nil
	}
	if d == nil {
		return out, fmt.Errorf("%s: %d candidates are eligible and no decider is configured", Decide, len(eligible))
	}
	if state == nil {
		state = map[string]any{}
	}
	state["eligible"] = out.Eligible
	raw, err := json.Marshal(state)
	if err != nil {
		return out, err
	}
	var scores []decider.ScoredChoice
	if v, ok := d.(decider.VisualDecider); ok && frame != nil {
		scores, err = v.RankVisualChoices(ctx, string(raw), p.Rules, eligible, frame())
	} else {
		scores, err = d.RankChoices(ctx, string(raw), p.Rules, eligible)
	}
	if err != nil {
		return out, fmt.Errorf("%s: %w", Decide, err)
	}
	scores, err = decider.Normalize(scores, eligible)
	if err != nil || len(scores) == 0 {
		return out, fmt.Errorf("%s: invalid ranking: %v", Decide, err)
	}
	out.Ranked, out.Scores, out.Chosen = true, scores, scores[0].ChoiceID
	return out, nil
}
