package actuator

import (
	"time"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func traceable(action string) bool {
	switch action {
	case "tap", "swipe", "key_tap", "key_hold", "key_down", "key_up", "mouse_click", "mouse_hold", "mouse_down", "mouse_up", "mouse_move_rel", "wheel", "wait":
		return true
	}
	return false
}

// tracedStep records the realized timing so a humanized run can be kept as a
// tape with exact durations.
func tracedStep(s recipe.Step, duration time.Duration) recipe.Step {
	out := s
	out.Timing = "exact"
	switch s.Action {
	case "swipe", "key_hold", "mouse_hold", "mouse_move_rel", "wait":
		out.DurationMS = int(duration.Milliseconds())
		if out.DurationMS < 1 && s.Action != "wait" && s.Action != "mouse_move_rel" {
			out.DurationMS = 1
		}
	}
	return out
}
