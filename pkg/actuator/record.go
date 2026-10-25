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
	// DragMin is the cursor travel, in client pixels, that turns a pointer
	// press into a swipe instead of a tap (default 8).
	DragMin int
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
	if o.DragMin <= 0 {
		o.DragMin = 8
	}
	return o
}

type pointerPress struct {
	at   time.Duration
	x, y int
}

// CompileInputs turns timed input events into exact-timing tape steps.
// Presses become key_down/key_up pairs so chords such as holding W while
// turning the camera survive; short presses collapse to key_tap. A run of
// wheel notches in one direction becomes one wheel step whose interval_ms
// spreads the notches over the recorded span.
//
// Events carrying Pointer were made with a visible cursor, in a menu rather
// than in the world: a left press and release becomes a tap at the press
// position, in the recording window's client pixels, or a swipe when the
// cursor travelled; a wheel run keeps the cursor position; cursor motion is
// dropped, because the tap positions already say where the cursor went.
// Positions scale with the window at run time through the recipe's reference
// size. Events of an unknown kind are counted in dropped. Keys still held at
// the end are released.
func CompileInputs(events []bridge.InputEvent, o RecordOptions) (steps []recipe.Step, dropped int) {
	o = o.withDefaults()
	sorted := append([]bridge.InputEvent(nil), events...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].At < sorted[j].At })
	var cursor time.Duration
	var motionStart, motionLast time.Duration
	dx, dy := 0, 0
	var wheelStart, wheelLast time.Duration
	wheel, wheelX, wheelY := 0, 0, 0
	wheelPointer := false
	held := map[string]time.Duration{}
	pointerHeld := map[string]bool{}
	presses := map[string]pointerPress{}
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
		if wheelPointer {
			step.X, step.Y = max(0, wheelX), max(0, wheelY)
		}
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
			if wheel != 0 && ((wheel > 0) != (notches > 0) || ev.At-wheelLast > o.WheelWindow || abs(wheel+notches) > recipe.MaxWheelNotches || ev.Pointer != wheelPointer) {
				flushWheel()
			}
			if wheel == 0 {
				wheelStart = ev.At
				wheelPointer, wheelX, wheelY = ev.Pointer, ev.X, ev.Y
			}
			wheel += notches
			wheelLast = ev.At
		case "move":
			if ev.Pointer {
				continue
			}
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
			if key == "" || held[key] != 0 || pointerHeld[key] {
				continue
			}
			if _, pressed := presses[key]; pressed {
				continue
			}
			if ev.Pointer && recipe.IsMouseButton(key) {
				if key == "LMB" {
					presses[key] = pointerPress{at: ev.At, x: ev.X, y: ev.Y}
					continue
				}
				gap(ev.At)
				pointerHeld[key] = true
				steps = append(steps, recipe.Step{Action: "mouse_down", Key: key, Timing: "exact"})
				lastDown = -1
				continue
			}
			gap(ev.At)
			held[key] = ev.At
			if held[key] == 0 {
				held[key] = 1
			}
			steps = append(steps, recipe.Step{Action: "key_down", Key: key, Timing: "exact"})
			lastDown = len(steps) - 1
		case "up":
			flushMotion()
			key := strings.ToUpper(ev.Key)
			if press, ok := presses[key]; ok {
				delete(presses, key)
				gap(press.at)
				// Some applications hide the cursor while a button is held; a
				// release without a position is a click where it was pressed.
				if !ev.Pointer || (abs(ev.X-press.x) < o.DragMin && abs(ev.Y-press.y) < o.DragMin) {
					steps = append(steps, recipe.Step{Action: "tap", X: max(0, press.x), Y: max(0, press.y), Timing: "exact"})
				} else {
					steps = append(steps, recipe.Step{Action: "swipe", X1: max(0, press.x), Y1: max(0, press.y), X2: max(0, ev.X), Y2: max(0, ev.Y), DurationMS: max(1, ms(ev.At-press.at)), Timing: "exact"})
				}
				cursor = ev.At
				lastDown = -1
				continue
			}
			if pointerHeld[key] {
				delete(pointerHeld, key)
				gap(ev.At)
				steps = append(steps, recipe.Step{Action: "mouse_up", Key: key, Timing: "exact"})
				lastDown = -1
				continue
			}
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
	names := make([]string, 0, len(held)+len(pointerHeld))
	for key := range held {
		names = append(names, key)
	}
	sort.Strings(names)
	for _, key := range names {
		steps = append(steps, recipe.Step{Action: "key_up", Key: key, Timing: "exact"})
	}
	names = names[:0]
	for key := range pointerHeld {
		names = append(names, key)
	}
	sort.Strings(names)
	for _, key := range names {
		steps = append(steps, recipe.Step{Action: "mouse_up", Key: key, Timing: "exact"})
	}
	return steps, dropped
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
