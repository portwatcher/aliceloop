package node

import "fmt"

// MacroStep is one step of an AliceRequire macro: a key tapped, a key held
// for hold_ms, or a wait with every key released. Keys are controller key
// codes as in Input.Key.
//
//	[{"key": 52}, {"wait_ms": 300}, {"key": 69}, {"wait_ms": 700}, {"key": 69}]
type MacroStep struct {
	Key    *int `json:"key,omitempty"`
	HoldMS int  `json:"hold_ms,omitempty"`
	WaitMS int  `json:"wait_ms,omitempty"`
}

const (
	// MaxMacroSteps and MaxMacroMS bound one macro: one rotation of a
	// four-character party (about 11 s with the switch settles the game
	// needs), not a whole fight. Nothing is observed while it runs.
	MaxMacroSteps = 40
	MaxMacroMS    = 15000
	// macroTapMS is the finite press a tapped key takes in the budget.
	macroTapMS = 40
)

// ValidateMacro checks the steps and returns the macro's planned duration.
func ValidateMacro(steps []MacroStep) (int, error) {
	if len(steps) == 0 || len(steps) > MaxMacroSteps {
		return 0, fmt.Errorf("macro needs 1–%d steps", MaxMacroSteps)
	}
	total := 0
	for i, s := range steps {
		switch {
		case s.Key != nil && s.WaitMS == 0:
			if *s.Key < 0 {
				return 0, fmt.Errorf("macro step %d: key code must be nonnegative", i+1)
			}
			if s.HoldMS < 0 || s.HoldMS > MaxHoldMS {
				return 0, fmt.Errorf("macro step %d: hold_ms must be 0–%d", i+1, MaxHoldMS)
			}
			total += max(s.HoldMS, macroTapMS)
		case s.Key == nil && s.HoldMS == 0 && s.WaitMS > 0:
			if s.WaitMS > MaxHoldMS {
				return 0, fmt.Errorf("macro step %d: wait_ms must be 1–%d", i+1, MaxHoldMS)
			}
			total += s.WaitMS
		default:
			return 0, fmt.Errorf("macro step %d needs a key (with an optional hold_ms) or a wait_ms", i+1)
		}
	}
	if total > MaxMacroMS {
		return 0, fmt.Errorf("macro lasts %d ms, more than %d", total, MaxMacroMS)
	}
	return total, nil
}
