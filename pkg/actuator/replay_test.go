package actuator

import (
	"context"
	"errors"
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

func TestCompileRoutePreservesChordsAndCollapsesTaps(t *testing.T) {
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	events := []bridge.InputEvent{
		{At: ms(0), Kind: "down", Key: "w"},
		{At: ms(100), Kind: "move", DX: 10},
		{At: ms(120), Kind: "move", DX: 10, DY: -2},
		{At: ms(500), Kind: "up", Key: "W"},
		{At: ms(600), Kind: "down", Key: "F"},
		{At: ms(650), Kind: "up", Key: "F"},
		{At: ms(660), Kind: "wheel", DY: 1},
		{At: ms(700), Kind: "down", Key: "LMB"},
		{At: ms(10), Kind: "down", Key: "W"}, // autorepeat arrives out of order and is ignored
	}
	steps, dropped := CompileRoute(events, RecordOptions{})
	var got []string
	for _, s := range steps {
		if s.Timing != "exact" {
			t.Fatalf("recorded step is not exact: %+v", s)
		}
		got = append(got, describe(s))
	}
	want := []string{"key_down W", "wait 100", "mouse_move_rel 20,-2 20", "wait 380", "key_up W", "wait 100", "key_tap F", "wait 50", "key_down LMB", "key_up LMB"}
	if dropped != 1 || strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("dropped=%d steps=%v", dropped, got)
	}
	if err := recipe.ValidateRouteSteps(steps); err != nil {
		t.Fatal(err)
	}
}

func describe(s recipe.Step) string {
	switch s.Action {
	case "wait":
		return "wait " + itoa(s.DurationMS)
	case "mouse_move_rel":
		return "mouse_move_rel " + itoa(s.DX) + "," + itoa(s.DY) + " " + itoa(s.DurationMS)
	}
	return s.Action + " " + s.Key
}

func itoa(n int) string {
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
		if n == 0 {
			break
		}
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

func replayRunner(d *inputLog, accepted bool) *Runner {
	return &Runner{Driver: d, Humanizer: NewHumanizer(1), Routes: map[string]recipe.Route{"bench": {
		Steps:           []recipe.Step{{Action: "key_down", Key: "W"}, {Action: "wait", DurationMS: 400}, {Action: "key_up", Key: "W"}, {Action: "key_hold", Key: "D", DurationMS: 350}},
		Accept:          &recipe.Condition{ROI: "prompt", Contains: "合成"},
		AcceptTimeoutMS: 500,
	}}, EvaluateCondition: func(context.Context, recipe.Condition) (bool, error) { return accepted, nil }}
}

func TestReplayAcceptsOnlyByObservation(t *testing.T) {
	d := &inputLog{}
	r := replayRunner(d, true)
	if err := r.Execute(context.Background(), recipe.Choice{ID: "walk", Steps: []recipe.Step{{Action: "replay", Route: "bench"}}}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(d.calls, "|") != "down W|up W|hold D" {
		t.Fatalf("replayed inputs: %v", d.calls)
	}
	d = &inputLog{}
	err := replayRunner(d, false).Execute(context.Background(), recipe.Choice{ID: "walk", Steps: []recipe.Step{{Action: "replay", Route: "bench"}}})
	if !errors.Is(err, ErrRouteFailed) || !errors.Is(err, ErrConditionTimeout) || len(d.calls) != 3 {
		t.Fatalf("missing acceptance: err=%v calls=%v", err, d.calls)
	}
	if err := replayRunner(d, true).Step(context.Background(), recipe.Step{Action: "replay", Route: "missing"}); err == nil {
		t.Fatal("unknown route accepted")
	}
}

func TestReplayAbortsOnDrift(t *testing.T) {
	d := &inputLog{}
	r := replayRunner(d, true)
	r.Realtime = true
	r.DefaultMotionROI = "world"
	r.MotionThreshold = .01
	probes := 0
	r.MotionProbe = func(_ context.Context, roi string) (float64, bool, error) {
		probes++
		if roi != "world" {
			t.Fatalf("probe roi %q", roi)
		}
		return 0, probes > 1, nil
	}
	err := r.Execute(context.Background(), recipe.Choice{ID: "walk", Steps: []recipe.Step{{Action: "replay", Route: "bench"}}})
	if !errors.Is(err, ErrRouteFailed) || !errors.Is(err, ErrRouteDrift) {
		t.Fatalf("drift not reported: %v", err)
	}
	// Baseline probe, then the probe after the 400ms W hold found no change.
	if probes != 2 || strings.Join(d.calls, "|") != "down W|up W" {
		t.Fatalf("probes=%d calls=%v", probes, d.calls)
	}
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
	if err := recipe.ValidateRouteSteps(traced); err != nil {
		t.Fatal(err)
	}
}
