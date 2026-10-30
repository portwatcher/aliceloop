package decider

import (
	"context"
	"fmt"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/nav"
)

// Escalate is the choice a first decider makes to hand the question to a
// smarter model.
const Escalate = "escalate"

// Escalating asks a fast decision model first and a smarter model only
// when the first cannot settle the question. This is the rule for when a
// run uses a Jev-like model and when it uses the LLM: First (Jev, Clef,
// Decisions: a calibrated distribution in a few hundred milliseconds)
// sees every question with one extra option, "escalate this to a smarter
// model"; Then (the configured chat model, which can read the screen and
// reason about it) is asked only when First chose that option, answered
// below MinConfidence, or failed. Both calls go through the run's cap.
type Escalating struct {
	First, Then Decider
	// MinConfidence is the top probability below which First's answer is
	// escalated (default 0.5).
	MinConfidence float64
	// OnEscalate is told why each escalation happened.
	OnEscalate func(reason string)

	mu         sync.Mutex
	escalated  int
	lastReason string
}

func (e *Escalating) Name() string { return e.First.Name() + "→" + e.Then.Name() }

// Escalations is how many questions went to Then.
func (e *Escalating) Escalations() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.escalated
}

func (e *Escalating) RankChoices(ctx context.Context, state, rules string, choices []nav.Choice) ([]ScoredChoice, error) {
	return e.RankVisualChoices(ctx, state, rules, choices, nil)
}

// RankVisualChoices asks First with the escalation option added, then
// Then with the original choices when First escalated.
func (e *Escalating) RankVisualChoices(ctx context.Context, state, rules string, choices []nav.Choice, frame []byte) ([]ScoredChoice, error) {
	if e.First == nil || e.Then == nil {
		return nil, fmt.Errorf("escalating decider needs both deciders")
	}
	minConf := e.MinConfidence
	if minConf <= 0 {
		minConf = 0.5
	}
	for _, c := range choices {
		if c.ID == Escalate {
			return nil, fmt.Errorf("choice id %q is reserved", Escalate)
		}
	}
	offered := append(append([]nav.Choice(nil), choices...), nav.Choice{ID: Escalate,
		Description: "Escalate this question to a smarter model: the screen or the state does not clearly match any other option."})
	scores, err := rank(ctx, e.First, state, rules, offered, frame)
	var why string
	switch {
	case err != nil:
		why = fmt.Sprintf("%s failed: %v", e.First.Name(), err)
	case len(scores) == 0 || scores[0].ChoiceID == Escalate:
		why = fmt.Sprintf("%s chose to escalate", e.First.Name())
	case scores[0].Probability < minConf:
		why = fmt.Sprintf("%s answered %s at p=%.2f, below %.2f", e.First.Name(), scores[0].ChoiceID, scores[0].Probability, minConf)
	default:
		kept := make([]ScoredChoice, 0, len(choices))
		for _, s := range scores {
			if s.ChoiceID != Escalate {
				kept = append(kept, s)
			}
		}
		return Normalize(kept, choices)
	}
	e.mu.Lock()
	e.escalated++
	e.lastReason = why
	e.mu.Unlock()
	if e.OnEscalate != nil {
		e.OnEscalate(why)
	}
	out, err := rank(ctx, e.Then, state, rules, choices, frame)
	if err != nil {
		return nil, fmt.Errorf("%s; %s: %w", why, e.Then.Name(), err)
	}
	for i := range out {
		if out[i].Reason != "" {
			out[i].Reason = "escalated (" + why + "): " + out[i].Reason
		}
	}
	return out, nil
}

// rank asks d with the frame when it takes one.
func rank(ctx context.Context, d Decider, state, rules string, choices []nav.Choice, frame []byte) ([]ScoredChoice, error) {
	if v, ok := d.(VisualDecider); ok && len(frame) > 0 {
		return v.RankVisualChoices(ctx, state, rules, choices, frame)
	}
	return d.RankChoices(ctx, state, rules, choices)
}
