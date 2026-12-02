package bridge

import (
	"fmt"
	"strings"
)

// MacroStep is one step of a timed macro: a key held for HoldMS (a finite
// tap when HoldMS is 0), a simultaneous Chord, or a released-key wait of WaitMS.
type MacroStep struct {
	Key    string
	Chord  []string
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
	MaxChordMS   = 1000
)

// MacroDuration validates the steps and returns the planned time in ms.
func MacroDuration(steps []MacroStep) (int, error) {
	if len(steps) == 0 || len(steps) > MaxMacroKeys {
		return 0, fmt.Errorf("macro needs 1 to %d steps", MaxMacroKeys)
	}
	total := 0
	for i, s := range steps {
		switch {
		case len(s.Chord) > 0:
			if s.Key != "" || s.WaitMS != 0 || len(s.Chord) < 2 || len(s.Chord) > 4 || s.HoldMS < 0 || s.HoldMS > MaxChordMS {
				return 0, fmt.Errorf("macro chord needs 2–4 distinct keys and hold 0–%d ms", MaxChordMS)
			}
			seen := map[string]bool{}
			for _, key := range s.Chord {
				key = strings.ToUpper(strings.TrimSpace(key))
				if key == "" || seen[key] {
					return 0, fmt.Errorf("macro chord keys must be nonempty and distinct")
				}
				seen[key] = true
			}
			total += max(s.HoldMS, MacroTapMS)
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
