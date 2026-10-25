package actuator

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

var ErrInputRelease = errors.New("input release failed")

type Runner struct {
	Driver      bridge.TargetDriver
	Humanizer   *Humanizer
	Realtime    bool
	LocateText  func(ctx context.Context, text, roi string) (bridge.TextBlock, error)
	LocateMatch func(context.Context, recipe.Step) (bridge.TextBlock, error)
	BeforeStep  func(ctx context.Context, index int, step recipe.Step) error
	// CheckAfterWait keeps the before-step observer after a successful
	// wait_until when it must also inspect signals outside that wait's cue.
	CheckAfterWait bool
	// DuringStep checks for urgent input while waiting or holding a key. Checks
	// run synchronously so capture and input never race the target driver.
	DuringStep        func(ctx context.Context) error
	PollInterval      time.Duration
	EvaluateCondition func(context.Context, recipe.Condition) (bool, error)
	// Pixel steps use the recipe's reference resolution. OCR boxes are already
	// in captured pixels and must not be scaled a second time.
	ReferenceSize image.Point
	FrameSize     image.Point
}

func (r *Runner) pixel(x, y int) (int, int) {
	if r.ReferenceSize.X > 0 && r.FrameSize.X > 0 {
		x = int(math.Round(float64(x) * float64(r.FrameSize.X) / float64(r.ReferenceSize.X)))
	}
	if r.ReferenceSize.Y > 0 && r.FrameSize.Y > 0 {
		y = int(math.Round(float64(y) * float64(r.FrameSize.Y) / float64(r.ReferenceSize.Y)))
	}
	return x, y
}

// TapCaptured taps a point in captured-frame pixels, such as the center of
// a screen text block, with the humanized click offset but no reference
// scaling.
func (r *Runner) TapCaptured(ctx context.Context, x, y int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.Humanizer == nil {
		r.Humanizer = NewHumanizer(time.Now().UnixNano())
	}
	x, y = r.Humanizer.Click(x, y)
	return r.Driver.Tap(ctx, max(0, x), max(0, y))
}

func (r *Runner) Execute(ctx context.Context, c recipe.Choice) (err error) {
	id, steps := c.ID, c.Steps
	var held []string
	heldSet := map[string]bool{}
	defer func() {
		if len(held) == 0 {
			return
		}
		kt, ok := r.Driver.(bridge.KeyToggle)
		if !ok {
			return
		}
		releaseCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		for _, k := range held {
			if heldSet[k] {
				if releaseErr := kt.KeyUp(releaseCtx, k); releaseErr != nil {
					err = errors.Join(err, fmt.Errorf("%w: release %s: %w", ErrInputRelease, k, releaseErr))
				}
			}
		}
	}()
	for i := 0; i < len(steps); i++ {
		s := steps[i]
		if d, ok := r.Driver.(bridge.TimedKeyTapBatch); ok && !hasHeldKeys(heldSet) && startsKeyBatch(steps, i) {
			if intervals, consumed := keyBatch(steps[i:]); consumed > 0 {
				if e := r.executeKeyBatch(ctx, d, i, s, intervals); e != nil {
					return fmt.Errorf("%s/%s: %w", id, s.Action, e)
				}
				i += consumed - 1
				continue
			}
		}
		// A successful wait_until supplied its own cue. Recheck separately when
		// the observer also watches reflexes outside that cue.
		if i > 0 && r.BeforeStep != nil && (steps[i-1].Action != "wait_until" || r.CheckAfterWait) {
			if e := r.BeforeStep(ctx, i, s); e != nil {
				return e
			}
		}
		if e := r.Step(ctx, s); e != nil {
			return fmt.Errorf("%s/%s: %w", id, s.Action, e)
		}
		switch s.Action {
		case "key_down", "mouse_down":
			k := s.PressedKey()
			if !heldSet[k] {
				held = append(held, k)
				heldSet[k] = true
			}
		case "key_up", "mouse_up":
			heldSet[s.PressedKey()] = false
		}
	}
	return nil
}

func hasHeldKeys(held map[string]bool) bool {
	for _, down := range held {
		if down {
			return true
		}
	}
	return false
}
func (r *Runner) wait(ctx context.Context, d time.Duration) error {
	if !r.Realtime {
		return ctx.Err()
	}
	if r.DuringStep == nil {
		return bridge.Wait(ctx, d)
	}
	interval := r.PollInterval
	if interval <= 0 {
		interval = 50 * time.Millisecond
	}
	deadline := time.Now().Add(d)
	for {
		remaining := time.Until(deadline)
		if remaining <= interval {
			return bridge.Wait(ctx, remaining)
		}
		if err := bridge.Wait(ctx, interval); err != nil {
			return err
		}
		if err := r.DuringStep(ctx); err != nil {
			return err
		}
	}
}
func (r *Runner) Step(ctx context.Context, s recipe.Step) error {
	if e := s.Validate(); e != nil {
		return e
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	if r.Humanizer == nil {
		r.Humanizer = NewHumanizer(time.Now().UnixNano())
	}
	h := r.Humanizer
	durationFor := h.Duration
	if s.Timing == "exact" {
		durationFor = func(ms int) time.Duration { return time.Duration(ms) * time.Millisecond }
	}
	duration := durationFor(s.DurationMS)
	switch s.Action {
	case "tap_match":
		if r.LocateMatch == nil {
			return fmt.Errorf("match locator is not configured")
		}
		b, err := r.LocateMatch(ctx, s)
		if err != nil {
			return err
		}
		if b.X < 0 || b.Y < 0 || b.W <= 0 || b.H <= 0 {
			return fmt.Errorf("match locator returned invalid bounds")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Detected coordinates already refer to captured pixels. Keep the tap
		// at the center of a potentially small icon, without jitter or scaling.
		return r.Driver.Tap(ctx, b.X+b.W/2, b.Y+b.H/2)
	case "tap":
		x, y := r.pixel(s.X, s.Y)
		x, y = h.Click(x, y)
		return r.Driver.Tap(ctx, max(0, x), max(0, y))
	case "tap_text", "tap_ocr_text":
		if r.LocateText == nil {
			return fmt.Errorf("text locator is not configured")
		}
		n := s.Repeat
		if n == 0 {
			n = 1
		}
		for i := 0; i < n; i++ {
			b, e := r.LocateText(ctx, s.Text, s.ROI)
			if e != nil {
				return e
			}
			if e := ctx.Err(); e != nil {
				return e
			}
			x, y := h.Click(b.X+b.W/2, b.Y+b.H/2)
			if e := r.Driver.Tap(ctx, max(0, x), max(0, y)); e != nil {
				return e
			}
			if i < n-1 {
				if e := r.wait(ctx, durationFor(s.IntervalMS)); e != nil {
					return e
				}
			}
		}
		return nil
	case "swipe":
		x1, y1 := r.pixel(s.X1, s.Y1)
		x2, y2 := r.pixel(s.X2, s.Y2)
		return r.Driver.Swipe(ctx, x1, y1, x2, y2, max(1, int(duration.Milliseconds())))
	case "key_tap", "mouse_click":
		key := s.Key
		if key == "" {
			key = "LMB"
		}
		n := s.Repeat
		if n == 0 {
			n = 1
		}
		for i := 0; i < n; i++ {
			if e := r.Driver.KeyTap(ctx, key); e != nil {
				return e
			}
			if i < n-1 {
				if e := r.wait(ctx, durationFor(s.IntervalMS)); e != nil {
					return e
				}
			}
		}
		return nil
	case "key_hold", "mouse_hold":
		key := s.Key
		if key == "" {
			key = "LMB"
		}
		if kt, ok := r.Driver.(bridge.KeyToggle); ok && r.DuringStep != nil && r.Realtime {
			if err := kt.KeyDown(ctx, key); err != nil {
				return err
			}
			err := r.wait(ctx, duration)
			releaseCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			releaseErr := kt.KeyUp(releaseCtx, key)
			if releaseErr != nil {
				releaseErr = fmt.Errorf("%w: release %s: %w", ErrInputRelease, key, releaseErr)
			}
			return errors.Join(err, releaseErr)
		}
		return r.Driver.KeyHold(ctx, key, max(1, int(duration.Milliseconds())))
	case "key_down", "mouse_down":
		if kt, ok := r.Driver.(bridge.KeyToggle); ok {
			return kt.KeyDown(ctx, s.PressedKey())
		}
		return fmt.Errorf("%s does not support %s", r.Driver.Name(), s.Action)
	case "key_up", "mouse_up":
		if kt, ok := r.Driver.(bridge.KeyToggle); ok {
			return kt.KeyUp(ctx, s.PressedKey())
		}
		return fmt.Errorf("%s does not support %s", r.Driver.Name(), s.Action)
	case "wheel":
		return r.wheel(ctx, s, durationFor)
	case "mouse_move_rel":
		// Longer movements retain local subdivision and visual interrupts.
		if d, ok := r.Driver.(bridge.TimedMouseMover); ok && duration <= bridge.MaxTimedInputMS*time.Millisecond {
			return d.TimedMouseMove(ctx, s.DX, s.DY, int(duration.Milliseconds()))
		}
		n := max(2, int(duration.Milliseconds()/15)+1)
		points := h.Curve(Point{}, Point{float64(s.DX), float64(s.DY)}, n)
		x, y := 0, 0
		for _, p := range points[1:] {
			nx, ny := int(math.Round(p.X)), int(math.Round(p.Y))
			if e := r.Driver.MouseMoveRel(ctx, nx-x, ny-y); e != nil {
				return e
			}
			x, y = nx, ny
			if e := r.wait(ctx, duration/time.Duration(n-1)); e != nil {
				return e
			}
		}
		return nil
	case "wait":
		return r.wait(ctx, duration)
	case "wait_until":
		return r.waitUntil(ctx, *s.Until, time.Duration(s.TimeoutMS)*time.Millisecond)
	case "text":
		if d, ok := r.Driver.(bridge.TextInput); ok {
			return d.InputText(ctx, s.Text)
		}
		return fmt.Errorf("%s does not support text input", r.Driver.Name())
	}
	return fmt.Errorf("unknown primitive %s", s.Action)
}

// wheel turns one notch at a time so interrupt checks and humanized intervals
// apply between notches, as they do between repeated clicks.
func (r *Runner) wheel(ctx context.Context, s recipe.Step, durationFor func(int) time.Duration) error {
	var at *image.Point
	if s.WheelAt() {
		x, y := r.pixel(s.X, s.Y)
		at = &image.Point{X: x, Y: y}
	}
	if w, ok := r.Driver.(bridge.TimedWheelInput); ok {
		interval := durationFor(s.IntervalMS)
		notches := s.DY
		if notches < 0 {
			notches = -notches
		}
		if interval <= 60000*time.Millisecond && time.Duration(notches-1)*interval <= bridge.MaxTimedInputMS*time.Millisecond {
			return w.TimedWheel(ctx, at, s.DY, int(interval.Milliseconds()))
		}
	}
	w, ok := r.Driver.(bridge.WheelInput)
	if !ok {
		return fmt.Errorf("%s does not support wheel", r.Driver.Name())
	}
	if at != nil {
		x, y := r.Humanizer.Click(at.X, at.Y)
		at = &image.Point{X: max(0, x), Y: max(0, y)}
	}
	notch, n := 1, s.DY
	if n < 0 {
		notch, n = -1, -n
	}
	for i := 0; i < n; i++ {
		if e := w.Wheel(ctx, at, notch); e != nil {
			return e
		}
		if i < n-1 {
			if e := r.wait(ctx, durationFor(s.IntervalMS)); e != nil {
				return e
			}
		}
	}
	return nil
}
