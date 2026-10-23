package actuator

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type Runner struct {
	Driver    bridge.TargetDriver
	Humanizer *Humanizer
	Realtime  bool
}

func (r *Runner) Execute(ctx context.Context, c recipe.Choice) error {
	for _, s := range c.Steps {
		if e := r.Step(ctx, s); e != nil {
			return fmt.Errorf("%s/%s: %w", c.ID, s.Action, e)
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
	case "swipe":
		return r.Driver.Swipe(ctx, s.X1, s.Y1, s.X2, s.Y2, max(1, int(duration.Milliseconds())))
	case "key_tap":
		n := s.Repeat
		if n == 0 {
			n = 1
		}
		for i := 0; i < n; i++ {
			if e := r.Driver.KeyTap(ctx, s.Key); e != nil {
				return e
			}
			if i < n-1 {
				if e := r.wait(ctx, h.Duration(s.IntervalMS)); e != nil {
					return e
				}
			}
		}
		return nil
	case "key_hold":
		return r.Driver.KeyHold(ctx, s.Key, max(1, int(duration.Milliseconds())))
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
