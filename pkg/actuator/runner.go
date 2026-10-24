package actuator

import (
	"context"
	"fmt"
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
}

func (r *Runner) Execute(ctx context.Context, c recipe.Choice) error {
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
	for i, s := range c.Steps {
		if i > 0 && r.BeforeStep != nil {
			if e := r.BeforeStep(ctx, i, s); e != nil {
				return e
			}
		}
		if e := r.Step(ctx, s); e != nil {
			return fmt.Errorf("%s/%s: %w", c.ID, s.Action, e)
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
	}
	return nil
}
func (r *Runner) wait(ctx context.Context, d time.Duration) error {
	if !r.Realtime {
		return ctx.Err()
	}
	return bridge.Wait(ctx, d)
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
	duration := h.Duration(s.DurationMS)
	switch s.Action {
	case "tap":
		x, y := h.Click(s.X, s.Y)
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
				if e := r.wait(ctx, h.Duration(s.IntervalMS)); e != nil {
					return e
				}
			}
		}
		return nil
	case "swipe":
		return r.Driver.Swipe(ctx, s.X1, s.Y1, s.X2, s.Y2, max(1, int(duration.Milliseconds())))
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
				if e := r.wait(ctx, h.Duration(s.IntervalMS)); e != nil {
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
	case "text":
		if d, ok := r.Driver.(bridge.TextInput); ok {
			return d.InputText(ctx, s.Text)
		}
		return fmt.Errorf("%s does not support text input", r.Driver.Name())
	}
	return fmt.Errorf("unknown primitive %s", s.Action)
}
