package actuator

import (
	"sort"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// RecordOptions tunes how captured input becomes route steps.
type RecordOptions struct {
	// MotionWindow groups mouse deltas into one relative move (default 50ms).
	MotionWindow time.Duration
	// TapMax collapses a press and release into key_tap (default 80ms).
	TapMax time.Duration
	// MinWait drops idle gaps shorter than this (default 20ms).
	MinWait time.Duration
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
	return o
}

// CompileRoute turns timed input events into exact-timing steps the runner
// can replay. Presses become key_down/key_up pairs so chords such as holding W
// while turning the camera survive; short presses collapse to key_tap. Wheel
// events have no input primitive and are counted in dropped. Keys still held
// at the end are released.
func CompileRoute(events []bridge.InputEvent, o RecordOptions) (steps []recipe.Step, dropped int) {
	o = o.withDefaults()
	sorted := append([]bridge.InputEvent(nil), events...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].At < sorted[j].At })
	var cursor time.Duration
	var motionStart, motionLast time.Duration
	dx, dy := 0, 0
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
	for _, ev := range sorted {
		switch ev.Kind {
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
