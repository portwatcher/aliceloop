package actuator

import (
	"context"
	"fmt"
	"image"
	"math"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type Runner struct {
	Driver     bridge.TargetDriver
	Humanizer  *Humanizer
	Realtime   bool
	LocateText func(ctx context.Context, text, roi string) (bridge.TextBlock, error)
	BeforeStep func(ctx context.Context, index int, step recipe.Step) error
	// DuringStep checks for urgent input while waiting or holding a key. Checks
	// run synchronously so capture and input never race the target driver.
	DuringStep        func(ctx context.Context) error
	PollInterval      time.Duration
	EvaluateCondition func(context.Context, recipe.Condition) (bool, error)
	// Pixel steps use the recipe's reference resolution. OCR boxes are already
	// in captured pixels and must not be scaled a second time.
	ReferenceSize image.Point
	FrameSize     image.Point
	// Routes are resolved recorded sequences for the replay action.
	Routes map[string]recipe.Route
	// MotionProbe returns the view change since its previous call for a motion
	// ROI; ok is false until two frames exist. Replays abort when a recorded
	// movement produces less change than MotionThreshold.
	MotionProbe      func(ctx context.Context, roi string) (score float64, ok bool, err error)
	MotionThreshold  float64
	DefaultMotionROI string
	// Trace receives each executed input with its realized exact timing, so an
	// exploratory run can be saved as a route.
	Trace func(recipe.Step)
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

func (r *Runner) Execute(ctx context.Context, c recipe.Choice) error {
	return r.executeSteps(ctx, c.ID, c.Steps, false, nil)
}

// executeSteps runs a macro with interrupt checks before each step. exact
// disables timing jitter for recorded routes; after runs following each step
// and may abort the macro.
func (r *Runner) executeSteps(ctx context.Context, id string, steps []recipe.Step, exact bool, after func(context.Context, recipe.Step) error) error {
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
				_ = kt.KeyUp(releaseCtx, k)
			}
		}
	}()
	for i, s := range steps {
		if exact {
			s.Timing = "exact"
		}
		// A successful wait_until already supplied a fresh observation. Avoid
		// delaying its follow-up input with a second capture/OCR round trip.
		if i > 0 && r.BeforeStep != nil && steps[i-1].Action != "wait_until" {
			if e := r.BeforeStep(ctx, i, s); e != nil {
				return e
			}
		}
		if e := r.Step(ctx, s); e != nil {
			return fmt.Errorf("%s/%s: %w", id, s.Action, e)
		}
		switch s.Action {
		case "key_down":
			k := strings.ToUpper(s.Key)
			if !heldSet[k] {
				held = append(held, k)
				heldSet[k] = true
			}
		case "key_up":
			heldSet[strings.ToUpper(s.Key)] = false
		}
		if after != nil {
			if e := after(ctx, s); e != nil {
				return e
			}
		}
	}
	return nil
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
func (r *Runner) Step(ctx context.Context, s recipe.Step) (err error) {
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
	if r.Trace != nil && traceable(s.Action) {
		defer func() {
			if err == nil {
				r.Trace(tracedStep(s, duration))
			}
		}()
	}
	switch s.Action {
	case "tap":
		x, y := r.pixel(s.X, s.Y)
		x, y = h.Click(x, y)
		return r.Driver.Tap(ctx, max(0, x), max(0, y))
	case "tap_text", "tap_ocr_text":
		if r.LocateText == nil {
			return fmt.Errorf("text locator is not configured")
		}
		b, e := r.LocateText(ctx, s.Text, s.ROI)
		if e != nil {
			return e
		}
		n := s.Repeat
		if n == 0 {
			n = 1
		}
		for i := 0; i < n; i++ {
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
			if err != nil {
				return err
			}
			return releaseErr
		}
		return r.Driver.KeyHold(ctx, key, max(1, int(duration.Milliseconds())))
	case "key_down":
		if kt, ok := r.Driver.(bridge.KeyToggle); ok {
			return kt.KeyDown(ctx, s.Key)
		}
		return fmt.Errorf("%s does not support key_down", r.Driver.Name())
	case "key_up":
		if kt, ok := r.Driver.(bridge.KeyToggle); ok {
			return kt.KeyUp(ctx, s.Key)
		}
		return fmt.Errorf("%s does not support key_up", r.Driver.Name())
	case "mouse_move_rel":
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
	case "replay":
		return r.replay(ctx, s.Route)
	case "text":
		if d, ok := r.Driver.(bridge.TextInput); ok {
			return d.InputText(ctx, s.Text)
		}
		return fmt.Errorf("%s does not support text input", r.Driver.Name())
	}
	return fmt.Errorf("unknown primitive %s", s.Action)
}
