package bridge

import (
	"context"
	"errors"
	"fmt"
)

// MacroStep is one step of a timed macro: a key held for HoldMS (a finite
// tap when HoldMS is 0), or a released-key wait of WaitMS.
type MacroStep struct {
	Key    string
	HoldMS int
	WaitMS int
}

// MaxMacroMS bounds one delegated macro; MacroTapMS is the finite press of
// a tapped key, as KeyTapPulseMS is for key batches. A macro is longer than
// a key batch because it carries a game's own rhythm (a combat rotation),
// and like a held key it is blind until it ends.
const (
	MaxMacroMS   = 20000
	MaxMacroKeys = 40
	MacroTapMS   = KeyTapPulseMS
)

// TimedMacro optionally transports a whole bounded key sequence to the
// controller, which runs it in order with its own timing and no intermediate
// capture. Implementations must validate the steps with MacroDuration, honor
// cancellation, and confirm cleanup (every key released) before reporting
// success. A failed macro is never replayed by the driver; the caller checks
// fresh observations before and after it. A wrapper whose inner driver has
// no timed macro returns ErrUnsupported before sending anything, and the
// caller falls back to primitives.
type TimedMacro interface {
	TimedMacro(ctx context.Context, steps []MacroStep) error
}

// ErrUnsupported is returned by an optional capability a wrapping driver
// exposes but its inner driver lacks; nothing was sent.
var ErrUnsupported = errors.New("unsupported by this driver")

// MacroDuration validates the steps and returns the planned time in ms.
func MacroDuration(steps []MacroStep) (int, error) {
	if len(steps) == 0 || len(steps) > MaxMacroKeys {
		return 0, fmt.Errorf("macro needs 1 to %d steps", MaxMacroKeys)
	}
	total := 0
	for i, s := range steps {
		switch {
		case s.Key != "" && s.WaitMS == 0 && s.HoldMS >= 0:
			total += max(s.HoldMS, MacroTapMS)
		case s.Key == "" && s.HoldMS == 0 && s.WaitMS > 0:
			total += s.WaitMS
		default:
			return 0, fmt.Errorf("macro step %d needs a key with a nonnegative hold or a positive wait", i+1)
		}
		if total > MaxMacroMS {
			return 0, fmt.Errorf("macro exceeds %dms", MaxMacroMS)
		}
	}
	return total, nil
}
