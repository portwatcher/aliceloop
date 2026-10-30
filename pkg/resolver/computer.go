package resolver

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"slices"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/operator"
)

// Inputs is what a computer-use resolver may send to the game, through
// the session that found the blocker: a click of one button at a point,
// one key by its driver name, typed text, and wheel notches at a point.
// Coordinates are screen pixels.
type Inputs interface {
	Click(ctx context.Context, x, y int, button string) error
	Key(ctx context.Context, name string) error
	Type(ctx context.Context, text string) error
	Scroll(ctx context.Context, x, y, notches int) error
}

// Computer is the computer-use resolver: on a blocker of its kinds that
// the recipe's recoveries did not clear, it lets the operator (the
// configured LLM) see the frame and drive the screen step by step —
// click, key, typed text, wheel — until it says done, gives up, or
// MaxSteps ran. It resolves only when the screen then differs from the
// blocker's (Pause's rule); whatever it cannot fix it declines
// (NotMine), so the last resolver pauses or stops as before. Every step
// is one model call under the run's cap, and the model's coordinates are
// scaled from the frame it saw to the screen.
type Computer struct {
	Operator operator.Operator
	// Kinds are the blocker kinds it handles (default: unknown_screen).
	Kinds []string
	// MaxSteps bounds the steps per blocker (default 8).
	MaxSteps int
	// Settle is the wait after an input before the screen is observed
	// (default 1 s).
	Settle time.Duration
	// Threshold is Pause's luminance-grid distance (default 0.08).
	Threshold float64
	// Rules is the recipe's context, the avoid labels included.
	Rules string
	// MaxWidth bounds the frame sent to the model (default 1024 px).
	MaxWidth int
}

func (Computer) Name() string { return "computer" }

// computerState is what the operator is told besides the frame.
type computerState struct {
	Kind   string   `json:"kind"`
	Node   string   `json:"node"`
	Screen string   `json:"screen,omitempty"`
	Reason string   `json:"reason,omitempty"`
	Tried  []string `json:"recoveries_tried,omitempty"`
}

func (m Computer) Resolve(ctx context.Context, b Blocker) (Outcome, string, error) {
	kinds := m.Kinds
	if len(kinds) == 0 {
		kinds = []string{"unknown_screen"}
	}
	switch {
	case m.Operator == nil:
		return NotMine, "no operator", nil
	case b.Nested:
		return NotMine, "nested blocker: a recovery's own blocker is not operated by the model", nil
	case !slices.Contains(kinds, b.Kind):
		return NotMine, fmt.Sprintf("kind %s is not one the operator handles", b.Kind), nil
	case b.Inputs == nil || b.Actor == nil || b.Frame == nil:
		return NotMine, "the session offers no inputs", nil
	}
	steps, settle, threshold, maxWidth := m.MaxSteps, m.Settle, m.Threshold, m.MaxWidth
	if steps <= 0 {
		steps = 8
	}
	if settle <= 0 {
		settle = time.Second
	}
	if threshold <= 0 {
		threshold = 0.08
	}
	if maxWidth <= 0 {
		maxWidth = 1024
	}
	var tried []string
	if b.Tried != nil {
		tried = *b.Tried
	}
	state, _ := json.Marshal(computerState{Kind: b.Kind, Node: b.Node, Screen: b.Screen, Reason: b.Reason, Tried: tried})
	frame, screen := b.Frame, b.Screen
	var history []operator.Record
	var log []string
	for step := 1; step <= steps; step++ {
		if err := ctx.Err(); err != nil {
			return Failed, strings.Join(log, "; "), err
		}
		png, w, h := encodeFrameScaled(frame, maxWidth)
		if png == nil {
			return NotMine, "frame could not be encoded", nil
		}
		a, err := m.Operator.Step(ctx, operator.Turn{Rules: m.Rules, State: string(state), Frame: png, Width: w, Height: h, History: history})
		if err != nil {
			log = append(log, fmt.Sprintf("step %d: %v", step, err))
			return NotMine, strings.Join(log, "; "), nil
		}
		rec := operator.Record{Step: step, Action: a}
		switch a.Kind {
		case operator.Done, operator.GiveUp:
			obs, obsErr := b.Actor.Observe(ctx)
			rec.Result = "stopped"
			log = append(log, fmt.Sprintf("step %d: %s", step, a))
			if a.Kind == operator.Done && obsErr == nil && changed(b.Screen, obs, b.Frame, threshold) {
				log = append(log, fmt.Sprintf("screen %q → %q", b.Screen, obs.Screen))
				return Resolved, strings.Join(log, "; "), nil
			}
			if a.Kind == operator.Done {
				log = append(log, "done but the screen is as the blocker's")
			}
			return NotMine, strings.Join(log, "; "), nil
		case operator.Wait:
		default:
			sx, sy := scale(frame, w, h)
			if err := m.send(ctx, b.Inputs, a, sx, sy); err != nil {
				rec.Result = err.Error()
			}
		}
		select {
		case <-ctx.Done():
			return Failed, strings.Join(log, "; "), ctx.Err()
		case <-time.After(settle):
		}
		obs, obsErr := b.Actor.Observe(ctx)
		switch {
		case obsErr != nil:
			rec.Result = join(rec.Result, "observe: "+obsErr.Error())
		case changed(screen, obs, frame, threshold):
			rec.Result = join(rec.Result, fmt.Sprintf("screen %q → %q", screen, obs.Screen))
			frame, screen = obs.Frame, obs.Screen
		default:
			rec.Result = join(rec.Result, "screen unchanged")
			frame = obs.Frame
		}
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
func (m Computer) send(ctx context.Context, in Inputs, a operator.Action, sx, sy float64) error {
	x, y := int(float64(a.X)*sx), int(float64(a.Y)*sy)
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
