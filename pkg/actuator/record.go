package actuator

import (
	"sort"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// RecordOptions tunes how captured input becomes tape steps.
type RecordOptions struct {
	// MotionWindow groups mouse deltas into one relative move (default 50ms).
	MotionWindow time.Duration
	// TapMax collapses a press and release into key_tap (default 80ms).
	TapMax time.Duration
	// MinWait drops idle gaps shorter than this (default 20ms).
	MinWait time.Duration
	// WheelWindow groups wheel notches in one direction into one wheel step
	// while each follows the previous within this gap (default 250ms).
	WheelWindow time.Duration
}

func (o RecordOptions) withDefaults() RecordOptions {
	if o.MotionWindow <= 0 {
		o.MotionWindow = 50 * time.Millisecond
	}
	if o.TapMax <= 0 {
		o.TapMax = 80 * time.Millisecond
	}
	if o.MinWait <= 0 {
		o.MinWait = 20 * time.Millisecond
	}
	if o.WheelWindow <= 0 {
		o.WheelWindow = 250 * time.Millisecond
	}
	return o
}

// CompileInputs turns timed input events into exact-timing tape steps.
// Presses become key_down/key_up pairs so chords such as holding W while
// turning the camera survive; short presses collapse to key_tap. A run of
// wheel notches in one direction becomes one wheel step whose interval_ms
// spreads the notches over the recorded span. Events of an unknown kind are
// counted in dropped. Keys still held at the end are released.
func CompileInputs(events []bridge.InputEvent, o RecordOptions) (steps []recipe.Step, dropped int) {
	o = o.withDefaults()
	sorted := append([]bridge.InputEvent(nil), events...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].At < sorted[j].At })
	var cursor time.Duration
	var motionStart, motionLast time.Duration
	dx, dy := 0, 0
	var wheelStart, wheelLast time.Duration
	wheel := 0
	held := map[string]time.Duration{}
	lastDown := -1
	ms := func(d time.Duration) int {
		v := int(d / time.Millisecond)
		if v > 300000 {
			v = 300000
		}
		return v
	}
	gap := func(at time.Duration) {
		if at-cursor >= o.MinWait {
			steps = append(steps, recipe.Step{Action: "wait", DurationMS: ms(at - cursor), Timing: "exact"})
		}
		if at > cursor {
			cursor = at
		}
	}
	flushMotion := func() {
		if dx == 0 && dy == 0 {
			return
		}
		gap(motionStart)
		duration := motionLast - motionStart
		if duration < 15*time.Millisecond {
			duration = 15 * time.Millisecond
		}
		steps = append(steps, recipe.Step{Action: "mouse_move_rel", DX: dx, DY: dy, DurationMS: ms(duration), Timing: "exact"})
		cursor = motionStart + duration
		dx, dy = 0, 0
		lastDown = -1
	}
	flushWheel := func() {
		if wheel == 0 {
			return
		}
		gap(wheelStart)
		n := abs(wheel)
		step := recipe.Step{Action: "wheel", DY: wheel, Timing: "exact"}
		if n > 1 {
			step.IntervalMS = ms(wheelLast-wheelStart) / (n - 1)
		}
		steps = append(steps, step)
		cursor = wheelStart + time.Duration(step.IntervalMS*(n-1))*time.Millisecond
		wheel = 0
		lastDown = -1
	}
	for _, ev := range sorted {
		if ev.Kind != "wheel" {
			flushWheel()
		}
		switch ev.Kind {
		case "wheel":
			flushMotion()
			notches := max(-recipe.MaxWheelNotches, min(recipe.MaxWheelNotches, ev.DY))
			if notches == 0 {
				continue
			}
			if wheel != 0 && ((wheel > 0) != (notches > 0) || ev.At-wheelLast > o.WheelWindow || abs(wheel+notches) > recipe.MaxWheelNotches) {
				flushWheel()
			}
			if wheel == 0 {
				wheelStart = ev.At
			}
			wheel += notches
			wheelLast = ev.At
		case "move":
			if dx == 0 && dy == 0 {
				motionStart = ev.At
			} else if ev.At-motionLast > o.MotionWindow {
				flushMotion()
				motionStart = ev.At
			}
			dx += ev.DX
			dy += ev.DY
			motionLast = ev.At
		case "down":
			flushMotion()
			key := strings.ToUpper(ev.Key)
			if _, pressed := held[key]; pressed || key == "" {
				continue
			}
			gap(ev.At)
			held[key] = ev.At
			steps = append(steps, recipe.Step{Action: "key_down", Key: key, Timing: "exact"})
			lastDown = len(steps) - 1
		case "up":
			flushMotion()
			key := strings.ToUpper(ev.Key)
			downAt, pressed := held[key]
			if !pressed {
				continue
			}
			delete(held, key)
			if lastDown == len(steps)-1 && steps[lastDown].Key == key && ev.At-downAt <= o.TapMax {
				steps[lastDown] = recipe.Step{Action: "key_tap", Key: key, Timing: "exact"}
				cursor = ev.At
				lastDown = -1
				continue
			}
			gap(ev.At)
			steps = append(steps, recipe.Step{Action: "key_up", Key: key, Timing: "exact"})
			lastDown = -1
		default:
			dropped++
		}
	}
	flushMotion()
	flushWheel()
	names := make([]string, 0, len(held))
	for key := range held {
		names = append(names, key)
	}
	sort.Strings(names)
	for _, key := range names {
		steps = append(steps, recipe.Step{Action: "key_up", Key: key, Timing: "exact"})
	}
	return steps, dropped
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
