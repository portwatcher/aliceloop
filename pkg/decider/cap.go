package decider

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/spend"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

// ErrCapped is returned once a run's model cap is reached; the caller treats
// it as "no decision", never as a reason to retry.
var ErrCapped = errors.New("run model cap reached")

// Cap is one run's model meter, shared by everything the run may ask a
// model (a decider's ranking, an escalation, a computer-use step): at
// most MaxCalls calls, and at most MaxUSD charged on the spend ledger
// since the cap was made (Spent reports that), every request guarded by
// Guard when one is set. The ledger's own ceiling (budget_usd) still
// applies on top. A call refused by the cap costs nothing and is counted.
type Cap struct {
	MaxCalls int
	MaxUSD   float64
	Guard    *spend.Guard
	// Spent is the dollars charged since the cap was made; nil means the
	// dollar cap is not measured and only MaxCalls bounds the calls.
	Spent func(context.Context) (float64, error)

	mu      sync.Mutex
	calls   int
	refused int
}

// Use is how many calls were admitted and how many the cap refused.
func (c *Cap) Use() (calls, refused int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls, c.refused
}

// Allow admits one more call or explains why not.
func (c *Cap) Allow(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.MaxCalls > 0 && c.calls >= c.MaxCalls {
		c.refused++
		return fmt.Errorf("%w: %d calls", ErrCapped, c.calls)
	}
	if c.Spent != nil && c.MaxUSD > 0 {
		spent, err := c.Spent(ctx)
		if err != nil {
			return fmt.Errorf("spend ledger: %w", err)
		}
		if spent >= c.MaxUSD {
			c.refused++
			return fmt.Errorf("%w: $%.4f of $%.4f", ErrCapped, spent, c.MaxUSD)
		}
	}
	c.calls++
	return nil
}

// Guarded is ctx with the spend guard attached, when the cap has one.
func (c *Cap) Guarded(ctx context.Context) context.Context {
	if c.Guard != nil {
		return transport.WithSpendGuard(ctx, c.Guard)
	}
	return ctx
}
