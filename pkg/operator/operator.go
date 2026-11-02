// Package operator is computer use for a stuck run: a model that sees
// the screen itself and drives it with the inputs a desktop agent has —
// click, double and right click, drag, a key, typed text, the wheel — one step
// at a time, each step one model call. It is the last model-backed stage
// of a blocker (design §8.6): the recipe's own recoveries come first; the
// operator is for the popup, prompt or text field the recipe never
// enumerated. In this mode the model reads the frame itself; Maa's OCR
// is not consulted, and the recipe's avoid labels are rules the model is
// told, not a check the engine can make.
package operator

import (
	"context"
	"fmt"
	"strings"
	"unicode"
)

// Action kinds a step may return.
const (
	Click       = "click"
	DoubleClick = "double_click"
	RightClick  = "right_click"
	Key         = "key"
	Type        = "type"
	Scroll      = "scroll"
	Drag        = "drag"
	Zoom        = "zoom"
	Wait        = "wait"
	// Done requests completion, confirmed on another fresh model turn.
	Done = "done"
	// GiveUp says the operator cannot handle this screen.
	GiveUp = "give_up"
)

// Kinds lists every action kind, in the order the model is shown them.
var Kinds = []string{Click, DoubleClick, RightClick, Drag, Key, Type, Scroll, Zoom, Wait, Done, GiveUp}

// Keys the operator may press, by the driver's key names.
var Keys = func() []string {
	names := []string{"ESC", "ENTER", "SPACE", "TAB", "BACKSPACE", "UP", "DOWN", "LEFT", "RIGHT"}
	for i := 1; i <= 12; i++ {
		names = append(names, fmt.Sprintf("F%d", i))
	}
	for r := 'A'; r <= 'Z'; r++ {
		names = append(names, string(r))
	}
	for r := '0'; r <= '9'; r++ {
		names = append(names, string(r))
	}
	return names
}()

// Bounds of one step.
const (
	// MaxText is the longest text one type step may enter.
	MaxText = 200
	// MaxScroll is the most wheel notches one scroll step may send.
	MaxScroll = 10
	// MaxDragMS bounds a finite drag, including a slider or puzzle piece.
	MaxDragMS = 5000
)

// Action is one step the model chose. Coordinates are pixels of the frame
// the model saw (the resolver scales them to the screen). Text is typed
// as given; Notches scroll down when positive.
type Action struct {
	Kind       string `json:"action"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	X2         int    `json:"x2,omitempty"`
	Y2         int    `json:"y2,omitempty"`
	DurationMS int    `json:"duration_ms,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	Key        string `json:"key,omitempty"`
	Text       string `json:"text,omitempty"`
	Notches    int    `json:"notches,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// Validate checks the action against the frame's size.
func (a Action) Validate(width, height int) error {
	switch a.Kind {
	case Click, DoubleClick, RightClick, Scroll, Drag, Zoom:
		if a.X < 0 || a.Y < 0 || a.X >= width || a.Y >= height {
			return fmt.Errorf("%s at (%d,%d) is outside the %dx%d frame", a.Kind, a.X, a.Y, width, height)
		}
		if a.Kind == Scroll && (a.Notches == 0 || a.Notches < -MaxScroll || a.Notches > MaxScroll) {
			return fmt.Errorf("scroll needs notches in ±1..%d", MaxScroll)
		}
		if a.Kind == Drag {
			if a.X2 < 0 || a.Y2 < 0 || a.X2 >= width || a.Y2 >= height {
				return fmt.Errorf("drag end (%d,%d) is outside the %dx%d frame", a.X2, a.Y2, width, height)
			}
			if a.DurationMS < 100 || a.DurationMS > MaxDragMS {
				return fmt.Errorf("drag needs duration_ms in 100..%d", MaxDragMS)
			}
		}
		if a.Kind == Zoom && (a.Width <= 0 || a.Height <= 0 || a.Width > width-a.X || a.Height > height-a.Y) {
			return fmt.Errorf("zoom rectangle must fit inside the %dx%d frame", width, height)
		}
	case Key:
		if !contains(Keys, a.Key) {
			return fmt.Errorf("key %q is not one the operator may press", a.Key)
		}
	case Type:
		if a.Text == "" || len(a.Text) > MaxText {
			return fmt.Errorf("type needs 1–%d bytes of text", MaxText)
		}
		for _, r := range a.Text {
			if unicode.IsControl(r) {
				return fmt.Errorf("typed text must not contain control characters; use a key step for ENTER")
			}
		}
	case Wait, Done, GiveUp:
	default:
		return fmt.Errorf("unknown action %q", a.Kind)
	}
	return nil
}

// String is the step as the evidence log shows it.
func (a Action) String() string {
	var s string
	switch a.Kind {
	case Click, DoubleClick, RightClick:
		s = fmt.Sprintf("%s (%d,%d)", a.Kind, a.X, a.Y)
	case Key:
		s = "key " + a.Key
	case Type:
		s = fmt.Sprintf("type %q", a.Text)
	case Scroll:
		s = fmt.Sprintf("scroll %d at (%d,%d)", a.Notches, a.X, a.Y)
	case Drag:
		s = fmt.Sprintf("drag (%d,%d) to (%d,%d) in %d ms", a.X, a.Y, a.X2, a.Y2, a.DurationMS)
	case Zoom:
		s = fmt.Sprintf("zoom (%d,%d) %dx%d", a.X, a.Y, a.Width, a.Height)
	default:
		s = a.Kind
	}
	if a.Reason != "" {
		s += ": " + strings.TrimSpace(a.Reason)
	}
	return s
}

// Record is one step taken and what came of it.
type Record struct {
	Step   int    `json:"step"`
	Action Action `json:"action"`
	// Result is "ok", the input's error, or what the screen did.
	Result string `json:"result,omitempty"`
}

// Turn is what the operator sees before a step: the rules, the state
// (JSON), the frame as a PNG of Width×Height pixels, and the steps so far.
type Turn struct {
	Rules, State  string
	Frame         []byte
	Width, Height int
	History       []Record
}

// Operator chooses the next step.
type Operator interface {
	Name() string
	Step(ctx context.Context, t Turn) (Action, error)
}

// Admit is a cap's gate: Allow admits one call, Guarded attaches the
// spend guard (decider.Cap has both).
type Admit interface {
	Allow(ctx context.Context) error
	Guarded(ctx context.Context) context.Context
}

// Capped bounds an operator by a run's cap: every step is one admitted
// call under the guard.
type Capped struct {
	Operator Operator
	Cap      Admit
}

func (c Capped) Name() string { return c.Operator.Name() + "/capped" }

func (c Capped) Step(ctx context.Context, t Turn) (Action, error) {
	if err := c.Cap.Allow(ctx); err != nil {
		return Action{}, err
	}
	return c.Operator.Step(c.Cap.Guarded(ctx), t)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
