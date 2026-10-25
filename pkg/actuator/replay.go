package actuator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

var (
	// ErrRouteFailed wraps a replay that ended without its acceptance
	// observation or drifted during a recorded movement. Reflex and stage
	// interrupts propagate unchanged and are not route failures.
	ErrRouteFailed = errors.New("route replay failed")
	ErrRouteDrift  = errors.New("no view change during a recorded movement")
)

// movementSpan is the shortest hold that should visibly move the view.
const movementSpan = 300 * time.Millisecond

// replay executes a recorded route with exact timing, aborts when a recorded
// movement produces no view change, and succeeds only once the acceptance
// observation is confirmed on fresh frames.
func (r *Runner) replay(ctx context.Context, name string) error {
	route, ok := r.Routes[name]
	if !ok {
		return fmt.Errorf("unknown route %q", name)
	}
	if route.Accept == nil {
		return fmt.Errorf("route %s has no acceptance observation", name)
	}
	roi := route.MotionROI
	if roi == "" {
		roi = r.DefaultMotionROI
	}
	probe := r.MotionProbe != nil && roi != "" && r.Realtime
	if probe {
		if _, _, err := r.MotionProbe(ctx, roi); err != nil {
			return err
		}
	}
	heldSince := map[string]time.Time{}
	err := r.executeSteps(ctx, "replay:"+name, route.Steps, true, func(ctx context.Context, s recipe.Step) error {
		key := strings.ToUpper(s.Key)
		moved := false
		switch s.Action {
		case "key_down":
			heldSince[key] = time.Now()
		case "key_up":
			if since, ok := heldSince[key]; ok {
				moved = time.Since(since) >= movementSpan
				delete(heldSince, key)
			}
		case "key_hold":
			moved = time.Duration(s.DurationMS)*time.Millisecond >= movementSpan
		}
		if !probe || !moved {
			return nil
		}
		score, ok, err := r.MotionProbe(ctx, roi)
		if err != nil {
			return err
		}
		if ok && score < r.MotionThreshold {
			return fmt.Errorf("%w: %s: %w after %s %s (%.4f < %.4f)", ErrRouteFailed, name, ErrRouteDrift, s.Action, key, score, r.MotionThreshold)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := r.waitUntil(ctx, *route.Accept, time.Duration(route.AcceptTimeoutMS)*time.Millisecond); err != nil {
		if errors.Is(err, ErrConditionTimeout) {
			return fmt.Errorf("%w: %s: acceptance %w", ErrRouteFailed, name, err)
		}
		return err
	}
	return nil
}

func traceable(action string) bool {
	switch action {
	case "tap", "swipe", "key_tap", "key_hold", "key_down", "key_up", "mouse_click", "mouse_hold", "mouse_move_rel", "wait":
		return true
	}
	return false
}

// tracedStep records the realized timing so a humanized run replays exactly.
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
