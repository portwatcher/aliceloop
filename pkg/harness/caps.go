package harness

import (
	"fmt"
	"time"
)

// Caps bound a build; all are mandatory (docs/contract.md C7).
type Caps struct {
	// BudgetUSD is the session's allowance across resumes.
	BudgetUSD float64
	// MaxToolCalls and MaxInputs count over the session's life.
	MaxToolCalls int
	MaxInputs    int
	// Timeout bounds this invocation's wall time.
	Timeout time.Duration
	// MaxOutputTokens caps each model response, reasoning included.
	MaxOutputTokens int
	// ImageLongSide is the long side of the copies the model sees.
	ImageLongSide int
}

// DefaultCaps are the CLI defaults.
func DefaultCaps() Caps {
	return Caps{BudgetUSD: 5, MaxToolCalls: 200, MaxInputs: 60, Timeout: 2 * time.Hour, MaxOutputTokens: 8192, ImageLongSide: 1280}
}

// Validate refuses a missing or out-of-range cap.
func (c Caps) Validate() error {
	switch {
	case !(c.BudgetUSD > 0 && c.BudgetUSD <= 1000):
		return fmt.Errorf("--budget-usd must be in (0, 1000]")
	case c.MaxToolCalls < 1 || c.MaxToolCalls > 5000:
		return fmt.Errorf("--max-tool-calls must be in 1..5000")
	case c.MaxInputs < 0 || c.MaxInputs > 2000:
		return fmt.Errorf("--max-inputs must be in 0..2000")
	case c.Timeout <= 0 || c.Timeout > 24*time.Hour:
		return fmt.Errorf("--timeout must be in (0, 24h]")
	case c.MaxOutputTokens < 256 || c.MaxOutputTokens > 131072:
		return fmt.Errorf("--max-output-tokens must be in 256..131072")
	case c.ImageLongSide < 256 || c.ImageLongSide > 2048:
		return fmt.Errorf("--image-long-side must be in 256..2048")
	}
	return nil
}

// Cap names.
const (
	CapBudget    = "budget"
	CapToolCalls = "tool_calls"
	CapInputs    = "inputs"
	CapTimeout   = "timeout"
)
