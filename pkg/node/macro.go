package node

import (
	"fmt"
	"strings"
)

// MacroStep is one step of an AliceRequire macro: a key tapped or held,
// a simultaneous chord, or a wait with every key released. Keys are controller key
// codes as in Input.Key.
//
//	[{"key": 52}, {"wait_ms": 300}, {"key": 69}, {"wait_ms": 700}, {"key": 69}]
//
// Two kinds of step are observed rather than timed, so the macro follows the
// game instead of a guess at its rhythm (BetterGI's Avatar.Switch verifies a
// switch on the HUD and retries it every 250 ms):
//
//   - "until" on a tapped key names a recognition node that must hit on a
//     fresh frame after the tap (the HUD showing the switched-to character);
//     the key is tapped again every retry_ms until it does, and the macro
//     fails after until_ms.
//   - "aim" is a step of its own: the camera turns toward the box of the
//     named node nearest the screen's vertical centre line (an enemy's
//     health bar), gain mouse units per pixel of offset per fresh frame,
//     until the offset is within aim_tolerance pixels or aim_ms has passed
//     (the macro goes on); with no box the camera sweeps aim_sweep units.
//
// Both need a session driver that captures while keys are sent.
type MacroStep struct {
	Key *int `json:"key,omitempty"`
	// Chord holds 2–4 distinct keys together; modifiers go first.
	Chord  []int `json:"chord,omitempty"`
	HoldMS int   `json:"hold_ms,omitempty"`
	WaitMS int   `json:"wait_ms,omitempty"`

	Until   string `json:"until,omitempty"`
	UntilMS int    `json:"until_ms,omitempty"`
	RetryMS int    `json:"retry_ms,omitempty"`

	Aim          string  `json:"aim,omitempty"`
	AimMS        int     `json:"aim_ms,omitempty"`
	Gain         float64 `json:"gain,omitempty"`
	AimTolerance int     `json:"aim_tolerance,omitempty"`
	AimSweep     int     `json:"aim_sweep,omitempty"`
}

// WatchItem is one recognition node observed on fresh frames while a macro
// runs and between its repeats. A hit stops the macro at once (what the
// frame after a blind macro would have shown: a dialog, the end of the
// fight, red health), or, with a key, taps or holds that key while the
// macro goes on: a reflex, such as a parry on a gold flash, not repeated
// within cooldown_ms.
type WatchItem struct {
	Node       string `json:"node"`
	Key        *int   `json:"key,omitempty"`
	HoldMS     int    `json:"hold_ms,omitempty"`
	CooldownMS int    `json:"cooldown_ms,omitempty"`
	// EveryMS runs the node on a frame only when that long has passed since
	// it last ran, for a state that persists for seconds (a dialog, the won
	// banner) read by a costly recognition (OCR, 68 ms a frame on
	// 2026-10-28); zero runs it on every frame.
	EveryMS int `json:"every_ms,omitempty"`
	// MinRise counts a color match's hit only when its matched pixel count
	// rose by at least this much since the previous frame it ran on: a
	// flash, not a standing colour such as a skill's gold glow (2026-10-30:
	// the ZZZ parry fired on 1–2 s gold effects). The first frame only sets
	// the baseline.
	MinRise int `json:"min_rise,omitempty"`
}

// MacroOutcome is the evidence of an observed macro.
type MacroOutcome struct {
	// Runs counts the completed repeats.
	Runs int `json:"runs"`
	// Interrupted names the watch node whose hit stopped the macro.
	Interrupted string `json:"interrupted,omitempty"`
	// Reflexes counts the taps each watch node with a key caused.
	Reflexes map[string]int `json:"reflexes,omitempty"`
	// Held counts the hits each min_rise item held back: a colour that
	// stood rather than rose.
	Held map[string]int `json:"held,omitempty"`
	// Frames counts the frames observed while the macro ran.
	Frames int `json:"frames"`
	// Recorded counts the frames record_ms saved.
	Recorded int `json:"recorded,omitempty"`
	// Aimed lists each aim step's final horizontal offset in pixels; an
	// offset beyond its tolerance means the step gave up.
	Aimed []int `json:"aimed,omitempty"`
}

const (
	// MaxMacroSteps and MaxMacroMS bound one run of a macro: one rotation of
	// a four-character party (about 11 s with the switch settles the game
	// needs), not a whole fight; Repeat runs it again, up to MaxMacroRepeat
	// times, with a fresh frame observed between runs.
	MaxMacroSteps  = 40
	MaxMacroMS     = 20000
	MaxMacroRepeat = 60
	// MacroTapMS is the finite press a tapped key takes in the budget.
	MacroTapMS = 40
	MaxChordMS = 1000
	// The observed steps' defaults (BetterGI retries a switch every 250 ms
	// and gives up after 30 tries; a charged attack waits for no aim).
	DefaultUntilMS      = 2000
	DefaultRetryMS      = 500
	DefaultAimMS        = 1500
	DefaultAimGain      = 0.3
	DefaultAimTolerance = 60
	DefaultAimSweep     = 300
	// MaxMinRise bounds a watch item's min_rise: a 4K frame's pixels.
	MaxMinRise = 3840 * 2160
	// MaxReflexFrames bounds the frames one observed macro saves at its
	// reflexes, about 1 MB each.
	MaxReflexFrames = 8
	// MinRecordMS and MaxRecordFrames bound record_ms: a frame at most every
	// 100 ms and at most 120 of them per macro (a 20 s fight at 250 ms).
	MinRecordMS     = 100
	MaxRecordFrames = 120
)

// Observed reports whether the step needs frames while the macro runs.
func (s MacroStep) Observed() bool { return s.Until != "" || s.Aim != "" }

// UntilBudget is the step's until_ms and retry_ms with the defaults applied.
func (s MacroStep) UntilBudget() (untilMS, retryMS int) {
	untilMS, retryMS = s.UntilMS, s.RetryMS
	if untilMS == 0 {
		untilMS = DefaultUntilMS
	}
	if retryMS == 0 {
		retryMS = DefaultRetryMS
	}
	return untilMS, retryMS
}

// AimBudget is the step's aim parameters with the defaults applied.
func (s MacroStep) AimBudget() (aimMS int, gain float64, tolerance, sweep int) {
	aimMS, gain, tolerance, sweep = s.AimMS, s.Gain, s.AimTolerance, s.AimSweep
	if aimMS == 0 {
		aimMS = DefaultAimMS
	}
	if gain == 0 {
		gain = DefaultAimGain
	}
	if tolerance == 0 {
		tolerance = DefaultAimTolerance
	}
	if sweep == 0 {
		sweep = DefaultAimSweep
	}
	return aimMS, gain, tolerance, sweep
}

// ValidateMacro checks the steps and returns one run's planned duration,
// an observed step counting as its whole budget.
func ValidateMacro(steps []MacroStep) (int, error) {
	if len(steps) == 0 || len(steps) > MaxMacroSteps {
		return 0, fmt.Errorf("macro needs 1–%d steps", MaxMacroSteps)
	}
	total := 0
	for i, s := range steps {
		ms, err := s.validate()
		if err != nil {
			return 0, fmt.Errorf("macro step %d: %w", i+1, err)
		}
		total += ms
	}
	if total > MaxMacroMS {
		return 0, fmt.Errorf("macro lasts %d ms, more than %d", total, MaxMacroMS)
	}
	return total, nil
}

func (s MacroStep) validate() (int, error) {
	switch {
	case len(s.Chord) > 0:
		if s.Key != nil || s.WaitMS != 0 || s.Until != "" || s.UntilMS != 0 || s.RetryMS != 0 || s.Aim != "" || s.AimMS != 0 || s.Gain != 0 || s.AimTolerance != 0 || s.AimSweep != 0 {
			return 0, fmt.Errorf("chord is a step of its own, with optional hold_ms")
		}
		if len(s.Chord) < 2 || len(s.Chord) > 4 || s.HoldMS < 0 || s.HoldMS > MaxChordMS {
			return 0, fmt.Errorf("chord needs 2–4 distinct key codes and hold_ms 0–%d", MaxChordMS)
		}
		seen := map[int]bool{}
		for _, key := range s.Chord {
			if key < 0 || key > 1<<31-1 || seen[key] {
				return 0, fmt.Errorf("chord key codes must be nonnegative and distinct")
			}
			seen[key] = true
		}
		return max(s.HoldMS, MacroTapMS), nil
	case s.Aim != "":
		if s.Key != nil || s.HoldMS != 0 || s.WaitMS != 0 || s.Until != "" {
			return 0, fmt.Errorf("aim is a step of its own")
		}
		if strings.TrimSpace(s.Aim) == "" {
			return 0, fmt.Errorf("aim names a recognition node")
		}
		aimMS, gain, tolerance, sweep := s.AimBudget()
		if aimMS < 1 || aimMS > MaxHoldMS || gain <= 0 || gain > 10 || tolerance < 1 || tolerance > 1000 || sweep < -MaxMoveDelta || sweep > MaxMoveDelta {
			return 0, fmt.Errorf("aim needs aim_ms 1–%d, a gain within 10, aim_tolerance 1–1000 and aim_sweep within ±%d", MaxHoldMS, MaxMoveDelta)
		}
		return aimMS, nil
	case s.Key != nil && s.WaitMS == 0:
		if *s.Key < 0 {
			return 0, fmt.Errorf("key code must be nonnegative")
		}
		if s.HoldMS < 0 || s.HoldMS > MaxHoldMS {
			return 0, fmt.Errorf("hold_ms must be 0–%d", MaxHoldMS)
		}
		if s.Until == "" {
			if s.UntilMS != 0 || s.RetryMS != 0 {
				return 0, fmt.Errorf("until_ms and retry_ms need an until node")
			}
			return max(s.HoldMS, MacroTapMS), nil
		}
		if strings.TrimSpace(s.Until) == "" || s.HoldMS != 0 {
			return 0, fmt.Errorf("until names a recognition node a tapped key must make true")
		}
		untilMS, retryMS := s.UntilBudget()
		if untilMS < 1 || untilMS > MaxHoldMS || retryMS < 1 || retryMS > untilMS {
			return 0, fmt.Errorf("until needs until_ms 1–%d and retry_ms 1–until_ms", MaxHoldMS)
		}
		return untilMS, nil
	case s.Key == nil && s.HoldMS == 0 && s.WaitMS > 0 && s.Until == "" && s.UntilMS == 0 && s.RetryMS == 0:
		if s.WaitMS > MaxHoldMS {
			return 0, fmt.Errorf("wait_ms must be 1–%d", MaxHoldMS)
		}
		return s.WaitMS, nil
	default:
		return 0, fmt.Errorf("needs a key, chord, wait_ms or aim")
	}
}

// ValidateWatch checks the watch items.
func ValidateWatch(items []WatchItem) error {
	for i, w := range items {
		if strings.TrimSpace(w.Node) == "" {
			return fmt.Errorf("watch item %d names a recognition node", i+1)
		}
		if w.Key != nil && *w.Key < 0 {
			return fmt.Errorf("watch item %d: key code must be nonnegative", i+1)
		}
		if w.HoldMS < 0 || w.HoldMS > MaxHoldMS || w.HoldMS > 0 && w.Key == nil {
			return fmt.Errorf("watch item %d: hold_ms needs a key and 0–%d ms", i+1, MaxHoldMS)
		}
		if w.CooldownMS < 0 || w.CooldownMS > 60000 || w.CooldownMS > 0 && w.Key == nil {
			return fmt.Errorf("watch item %d: cooldown_ms needs a key and 0–60000 ms", i+1)
		}
		if w.EveryMS < 0 || w.EveryMS > 60000 {
			return fmt.Errorf("watch item %d: every_ms must be 0–60000", i+1)
		}
		if w.MinRise < 0 || w.MinRise > MaxMinRise {
			return fmt.Errorf("watch item %d: min_rise must be 0–%d pixels", i+1, MaxMinRise)
		}
	}
	return nil
}

// MacroObserved reports whether the input needs frames while its macro
// runs: a watch, more than one run, a recording, or an observed step.
func (in Input) MacroObserved() bool {
	if len(in.Watch) > 0 || in.Repeat > 1 || in.RecordMS > 0 {
		return true
	}
	for _, s := range in.Macro {
		if s.Observed() {
			return true
		}
	}
	return false
}
