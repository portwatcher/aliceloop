package decider

import (
	"context"

	"github.com/portwatcher/aliceloop/pkg/nav"
)

// Capped bounds a decider by a run's Cap: every ranking is one call
// admitted by the cap and made under its spend guard.
type Capped struct {
	Decider Decider
	*Cap
}

func (c *Capped) Name() string { return c.Decider.Name() + "/capped" }

func (c *Capped) RankChoices(ctx context.Context, state, rules string, choices []nav.Choice) ([]ScoredChoice, error) {
	if err := c.Allow(ctx); err != nil {
		return nil, err
	}
	return c.Decider.RankChoices(c.Guarded(ctx), state, rules, choices)
}

// WithoutFrames is d for questions that must not carry a frame: it does not
// implement VisualDecider, whatever d does.
func WithoutFrames(d Decider) Decider { return struct{ Decider }{d} }

// RankVisualChoices passes the frame on when the inner decider takes one.
func (c *Capped) RankVisualChoices(ctx context.Context, state, rules string, choices []nav.Choice, frame []byte) ([]ScoredChoice, error) {
	if err := c.Allow(ctx); err != nil {
		return nil, err
	}
	if v, ok := c.Decider.(VisualDecider); ok {
		return v.RankVisualChoices(c.Guarded(ctx), state, rules, choices, frame)
	}
	return c.Decider.RankChoices(c.Guarded(ctx), state, rules, choices)
}
