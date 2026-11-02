package resolver

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"slices"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/operator"
)

// Inputs is what a computer-use resolver may send to the game, through
// the session that found the blocker: a click of one button at a point,
// a finite drag, one key by its driver name, typed text and wheel notches.
// Coordinates are screen pixels.
type Inputs interface {
	Click(ctx context.Context, x, y int, button string) error
	Drag(ctx context.Context, x, y, x2, y2, ms int) error
	Key(ctx context.Context, name string) error
	Type(ctx context.Context, text string) error
	Scroll(ctx context.Context, x, y, notches int) error
}

// Computer lets the configured operator clear a blocker through bounded
// computer use. Completion requires two done decisions separated by a fresh
// observation; neither an animated challenge nor a refreshed image is proof
// of success. The run's shared call and spend caps still apply to every step.
type Computer struct {
	Operator operator.Operator
	// Kinds are the blocker kinds it handles (default: DefaultKinds plus captcha).
	Kinds []string
	// MaxSteps bounds the steps per blocker (default 32).
	MaxSteps int
	// Settle is the wait after an input before the screen is observed
	// (default 1 s).
	Settle time.Duration
	// Threshold is the luminance-grid distance used for progress feedback
	// (default 0.08); completion is judged on fresh model turns.
	Threshold float64
	// Rules is the recipe's context, the avoid labels included.
	Rules string
	// MaxWidth optionally bounds the overview. Zero preserves every captured
	// pixel. Zoom crops always preserve the captured resolution.
	MaxWidth int
}

func (Computer) Name() string { return "computer" }

// computerState is what the operator is told besides the frame.
type computerState struct {
	Kind           string          `json:"kind"`
	Node           string          `json:"node"`
	Screen         string          `json:"screen,omitempty"`
	Reason         string          `json:"reason,omitempty"`
	Tried          []string        `json:"recoveries_tried,omitempty"`
	Step           int             `json:"step"`
	StepsRemaining int             `json:"steps_remaining"`
	Verifying      bool            `json:"verifying_completion"`
	View           image.Rectangle `json:"view"`
}

func (m Computer) Resolve(ctx context.Context, b Blocker) (Outcome, string, error) {
	kinds := m.Kinds
	if len(kinds) == 0 {
		kinds = append(append([]string(nil), DefaultKinds...), KindCaptcha)
	}
	switch {
	case m.Operator == nil:
		return NotMine, "no operator", nil
	case b.Nested:
		return NotMine, "nested blocker: a recovery's own blocker is not operated by the model", nil
	case !slices.Contains(kinds, b.Kind):
		return NotMine, fmt.Sprintf("kind %s is not one the operator handles", b.Kind), nil
	case b.Inputs == nil || b.Actor == nil || b.Frame == nil || b.Frame.Bounds().Empty():
		return NotMine, "the session offers no inputs", nil
	}
	steps, settle, threshold, maxWidth := m.MaxSteps, m.Settle, m.Threshold, m.MaxWidth
	if steps <= 0 {
		steps = 32
	}
	if settle <= 0 {
		settle = time.Second
	}
	if threshold <= 0 {
		threshold = 0.08
	}
	var tried []string
	if b.Tried != nil {
		tried = *b.Tried
	}
	frame, screen := b.Frame, b.Screen
	// A previous recovery may have refreshed the challenge since Blocker.Frame.
	if obs, err := b.Actor.Observe(ctx); err != nil || !usableFrame(obs.Frame) {
		return NotMine, fmt.Sprintf("initial observation unavailable: %v", err), nil
	} else {
		frame, screen = obs.Frame, obs.Screen
	}
	view := image.Rectangle{}
	verifying := false
	var history []operator.Record
	var log []string
	for step := 1; step <= steps; step++ {
		if err := ctx.Err(); err != nil {
			return Failed, strings.Join(log, "; "), err
		}
		img, rect := computerView(frame, view)
		limit := maxWidth
		if limit <= 0 || !view.Empty() {
			limit = rect.Dx()
		}
		png, w, h := encodeFrameScaled(img, limit)
		if png == nil {
			return NotMine, "frame could not be encoded", nil
		}
		state, _ := json.Marshal(computerState{Kind: b.Kind, Node: b.Node, Screen: screen, Reason: b.Reason, Tried: tried,
			Step: step, StepsRemaining: steps - step + 1, Verifying: verifying, View: rect})
		a, err := m.Operator.Step(ctx, operator.Turn{Rules: m.Rules, State: string(state), Frame: png, Width: w, Height: h, History: history})
		if err != nil {
			log = append(log, fmt.Sprintf("step %d: %v", step, err))
			return NotMine, strings.Join(log, "; "), nil
		}
		rec := operator.Record{Step: step, Action: a}
		sx, sy := scale(img, w, h)
		wasVerifying := verifying
		verifying = false
		if err := a.Validate(w, h); err != nil {
			rec.Result = err.Error()
		} else {
			switch a.Kind {
			case operator.GiveUp:
				log = append(log, fmt.Sprintf("step %d: %s", step, a))
				return NotMine, strings.Join(log, "; "), nil
			case operator.Done:
				// Refresh even a cropped view before confirming completion. A
				// second model decision, not a pixel distance, judges success.
				if wasVerifying {
					log = append(log, fmt.Sprintf("step %d: %s; completion confirmed on a fresh frame", step, a))
					return Resolved, strings.Join(log, "; "), nil
				}
				obs, obsErr := b.Actor.Observe(ctx)
				if obsErr != nil || !usableFrame(obs.Frame) {
					log = append(log, fmt.Sprintf("step %d: completion observation unavailable: %v", step, obsErr))
					return NotMine, strings.Join(log, "; "), nil
				} else {
					frame, screen, view = obs.Frame, obs.Screen, image.Rectangle{}
					verifying = true
					rec.Result = "verify completion on the fresh full screen; if the challenge remains or refreshed, keep solving"
				}
			case operator.Zoom:
				view = image.Rect(rect.Min.X+int(float64(a.X)*sx), rect.Min.Y+int(float64(a.Y)*sy),
					rect.Min.X+int(float64(a.X+a.Width)*sx), rect.Min.Y+int(float64(a.Y+a.Height)*sy))
				rec.Result = "native-resolution crop; all coordinates now refer to this crop"
			case operator.Wait:
			default:
				if err := m.send(ctx, b.Inputs, a, sx, sy, rect.Min); err != nil {
					rec.Result = err.Error()
				}
			}
		}
		if a.Kind == operator.Done || a.Kind == operator.Zoom {
			history = append(history, rec)
			log = append(log, fmt.Sprintf("step %d: %s → %s", step, a, rec.Result))
			continue
		}
		select {
		case <-ctx.Done():
			return Failed, strings.Join(log, "; "), ctx.Err()
		case <-time.After(settle):
		}
		obs, obsErr := b.Actor.Observe(ctx)
		switch {
		case obsErr != nil || !usableFrame(obs.Frame):
			rec.Result = join(rec.Result, fmt.Sprintf("observation unavailable: %v", obsErr))
			log = append(log, fmt.Sprintf("step %d: %s → %s", step, a, rec.Result))
			return NotMine, strings.Join(log, "; "), nil
		case changed(screen, obs, frame, threshold):
			rec.Result = join(rec.Result, fmt.Sprintf("screen %q → %q", screen, obs.Screen))
			frame, screen = obs.Frame, obs.Screen
		default:
			rec.Result = join(rec.Result, "screen unchanged")
			frame = obs.Frame
		}
		view = image.Rectangle{}
		if rec.Result == "" {
			rec.Result = "ok"
		}
		history = append(history, rec)
		log = append(log, fmt.Sprintf("step %d: %s → %s", step, a, rec.Result))
	}
	log = append(log, fmt.Sprintf("%d steps without done", steps))
	return NotMine, strings.Join(log, "; "), nil
}

// send is one action as inputs, scaled from the frame the model saw.
func (m Computer) send(ctx context.Context, in Inputs, a operator.Action, sx, sy float64, origin image.Point) error {
	x, y := origin.X+int(float64(a.X)*sx), origin.Y+int(float64(a.Y)*sy)
	switch a.Kind {
	case operator.Click:
		return in.Click(ctx, x, y, "left")
	case operator.DoubleClick:
		if err := in.Click(ctx, x, y, "left"); err != nil {
			return err
		}
		return in.Click(ctx, x, y, "left")
	case operator.RightClick:
		return in.Click(ctx, x, y, "right")
	case operator.Drag:
		return in.Drag(ctx, x, y, origin.X+int(float64(a.X2)*sx), origin.Y+int(float64(a.Y2)*sy), a.DurationMS)
	case operator.Key:
		return in.Key(ctx, a.Key)
	case operator.Type:
		return in.Type(ctx, a.Text)
	case operator.Scroll:
		return in.Scroll(ctx, x, y, a.Notches)
	}
	return fmt.Errorf("unknown action %s", a.Kind)
}

// scale is the screen pixels per frame pixel, per axis.
func scale(img image.Image, w, h int) (float64, float64) {
	b := img.Bounds()
	if w <= 0 || h <= 0 {
		return 1, 1
	}
	return float64(b.Dx()) / float64(w), float64(b.Dy()) / float64(h)
}

func join(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

func usableFrame(img image.Image) bool { return img != nil && !img.Bounds().Empty() }

// The view is in captured-frame coordinates; the operator sees an origin-zero
// image. Keeping the origin separate also handles captures with nonzero bounds.
func computerView(frame image.Image, view image.Rectangle) (image.Image, image.Rectangle) {
	bounds := frame.Bounds()
	if view.Empty() {
		view = bounds
	} else {
		view = view.Intersect(bounds)
		if view.Empty() {
			view = bounds
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, view.Dx(), view.Dy()))
	draw.Draw(img, img.Bounds(), frame, view.Min, draw.Src)
	return img, view
}
