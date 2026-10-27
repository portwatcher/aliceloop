package bridge

import "fmt"

// MacroStep is one step of a timed macro: a key held for HoldMS (a finite
// tap when HoldMS is 0), or a released-key wait of WaitMS.
type MacroStep struct {
	Key    string
	HoldMS int
	WaitMS int
}

// MaxMacroMS bounds one macro; MacroTapMS is the finite press of a tapped
// key, as KeyTapPulseMS is for key batches. A macro is longer than a key
// batch because it carries a game's own rhythm (a combat rotation).
const (
	MaxMacroMS   = 20000
	MaxMacroKeys = 40
	MacroTapMS   = KeyTapPulseMS
)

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
