package actuator

import (
	"context"
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type inputLog struct {
	calls []string
}

func (l *inputLog) Name() string                  { return "log" }
func (l *inputLog) Connect(context.Context) error { return nil }
func (l *inputLog) Close() error                  { return nil }
func (l *inputLog) Screencap(context.Context) (image.Image, []byte, error) {
	return image.NewRGBA(image.Rect(0, 0, 8, 8)), nil, nil
}
func (l *inputLog) RecognizeROI(context.Context, image.Image, [4]float64, string) (string, []bridge.TextBlock, error) {
	return "", nil, nil
}
func (l *inputLog) Tap(_ context.Context, x, y int) error {
	l.calls = append(l.calls, "tap")
	return nil
}
func (l *inputLog) Swipe(context.Context, int, int, int, int, int) error {
	l.calls = append(l.calls, "swipe")
	return nil
}
func (l *inputLog) KeyTap(_ context.Context, k string) error {
	l.calls = append(l.calls, "tap "+k)
	return nil
}
func (l *inputLog) KeyHold(_ context.Context, k string, ms int) error {
	l.calls = append(l.calls, "hold "+k)
	return nil
}
func (l *inputLog) KeyDown(_ context.Context, k string) error {
	l.calls = append(l.calls, "down "+k)
	return nil
}
func (l *inputLog) KeyUp(_ context.Context, k string) error {
	l.calls = append(l.calls, "up "+k)
	return nil
}
func (l *inputLog) MouseMoveRel(context.Context, int, int) error {
	l.calls = append(l.calls, "move")
	return nil
}

func TestCompileInputsPreservesChordsAndCollapsesTaps(t *testing.T) {
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	events := []bridge.InputEvent{
		{At: ms(0), Kind: "down", Key: "w"},
		{At: ms(100), Kind: "move", DX: 10},
		{At: ms(120), Kind: "move", DX: 10, DY: -2},
		{At: ms(500), Kind: "up", Key: "W"},
		{At: ms(600), Kind: "down", Key: "F"},
		{At: ms(650), Kind: "up", Key: "F"},
		{At: ms(660), Kind: "wheel", DY: 1},
		{At: ms(680), Kind: "hwheel", DX: 1}, // no primitive: dropped
		{At: ms(700), Kind: "down", Key: "LMB"},
		{At: ms(10), Kind: "down", Key: "W"}, // autorepeat arrives out of order and is ignored
	}
	steps, dropped := CompileInputs(events, RecordOptions{})
	var got []string
	for _, s := range steps {
		if s.Timing != "exact" {
			t.Fatalf("recorded step is not exact: %+v", s)
		}
		got = append(got, describe(s))
	}
	want := []string{"key_down W", "wait 100", "mouse_move_rel 20,-2 20", "wait 380", "key_up W", "wait 100", "key_tap F", "wheel 1/0", "wait 40", "key_down LMB", "key_up LMB"}
	if dropped != 1 || strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("dropped=%d steps=%v", dropped, got)
	}
	if err := recipe.ValidateTapeSteps(steps); err != nil {
		t.Fatal(err)
	}
}

func TestCompileInputsGroupsWheelNotches(t *testing.T) {
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	events := []bridge.InputEvent{
		{At: ms(0), Kind: "wheel", DY: 1},
		{At: ms(90), Kind: "wheel", DY: 1},
		{At: ms(180), Kind: "wheel", DY: 1},
		{At: ms(200), Kind: "wheel", DY: -1}, // reversal starts a new step
		{At: ms(800), Kind: "wheel", DY: -2}, // a pause starts a new step
		{At: ms(900), Kind: "move", DX: 4},
		{At: ms(920), Kind: "wheel", DY: 250}, // bounded per step
	}
	steps, dropped := CompileInputs(events, RecordOptions{})
	var got []string
	for _, s := range steps {
		got = append(got, describe(s))
	}
	want := []string{"wheel 3/90", "wait 20", "wheel -1/0", "wait 600", "wheel -2/0", "wait 100", "mouse_move_rel 4,0 15", "wheel 100/0"}
	if dropped != 0 || strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("dropped=%d steps=%v", dropped, got)
	}
	if starts := recipe.StepStartsMS(steps); starts[1] != 180 || starts[2] != 200 {
		t.Fatalf("tape timeline lost the scroll span: %v", starts)
	}
	if err := recipe.ValidateTapeSteps(steps); err != nil {
		t.Fatal(err)
	}
}

func describe(s recipe.Step) string {
	switch s.Action {
	case "wait":
		return fmt.Sprintf("wait %d", s.DurationMS)
	case "mouse_move_rel":
		return fmt.Sprintf("mouse_move_rel %d,%d %d", s.DX, s.DY, s.DurationMS)
	case "wheel":
		return fmt.Sprintf("wheel %d/%d", s.DY, s.IntervalMS)
	}
	return s.Action + " " + s.Key
}

func TestTraceRecordsRealizedExactTiming(t *testing.T) {
	d := &inputLog{}
	var traced []recipe.Step
	r := &Runner{Driver: d, Humanizer: NewHumanizer(7), Trace: func(s recipe.Step) { traced = append(traced, s) }, LocateText: func(context.Context, string, string) (bridge.TextBlock, error) {
		return bridge.TextBlock{X: 1, Y: 1, W: 2, H: 2}, nil
	}}
	err := r.Execute(context.Background(), recipe.Choice{ID: "mixed", Steps: []recipe.Step{{Action: "key_hold", Key: "W", DurationMS: 100}, {Action: "tap_text", Text: "x"}, {Action: "mouse_move_rel", DX: 30, DurationMS: 45}, {Action: "key_tap", Key: "F"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(traced) != 3 || traced[0].Action != "key_hold" || traced[0].Timing != "exact" || traced[0].DurationMS < 80 || traced[0].DurationMS > 120 || traced[1].Action != "mouse_move_rel" || traced[2].Action != "key_tap" {
		t.Fatalf("traced=%+v", traced)
	}
	if err := recipe.ValidateTapeSteps(traced); err != nil {
		t.Fatal(err)
	}
}
