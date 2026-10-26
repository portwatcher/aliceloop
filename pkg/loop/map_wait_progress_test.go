package loop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func mapWaitEngine() (*Engine, *freshTextDriver) {
	e, d := waitProgressEngine()
	e.Realtime = true
	e.Runner.DuringStep = nil
	return e, d
}

func mapWaitText(text string) []bridge.TextBlock {
	return []bridge.TextBlock{{Text: text, X: 20, Y: 30, W: 140, H: 20, Confidence: .99}}
}

func TestMapWaitStopsOpeningAndBothClosingFormsOnThirdFrame(t *testing.T) {
	for _, tc := range []struct {
		name, text, label string
		want              bool
	}{
		{"opening", "World", "Map", true},
		{"explicit closing", "Map", "World", true},
		{"default closing", "Map", "Map", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, d := mapWaitEngine()
			d.blocks = func(int) []bridge.TextBlock { return mapWaitText(tc.text) }
			stageStart := e.esc.stageStart
			ok, err := e.waitCondition(context.Background(), recipe.Condition{ROI: "status", Equals: tc.label}, tc.want, time.Second)
			if ok || !errors.Is(err, ErrConditionNoProgress) || d.captures != 3 || !e.esc.stageStart.Equal(stageStart) {
				t.Fatalf("ok=%t err=%v captures=%d stageStartChanged=%t", ok, err, d.captures, !e.esc.stageStart.Equal(stageStart))
			}
		})
	}
}

func TestMapWaitSuccessSafetyAndCancellationPrecedeProgress(t *testing.T) {
	for _, want := range []bool{true, false} {
		for _, mode := range []string{"success", "security", "cancel"} {
			t.Run(fmt.Sprintf("want=%t/%s", want, mode), func(t *testing.T) {
				e, d := mapWaitEngine()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				d.blocks = func(n int) []bridge.TextBlock {
					text := "Loading"
					if (n == 3) == want {
						text = "Map"
					}
					if n == 3 && mode == "security" {
						text += " verify"
					}
					return mapWaitText(text)
				}
				if mode == "cancel" {
					d.onRead = func(n int) {
						if n == 3 {
							cancel()
						}
					}
				}
				ok, err := e.waitCondition(ctx, recipe.Condition{ROI: "status", Contains: "Map"}, want, time.Second)
				if d.captures != 3 || errors.Is(err, ErrConditionNoProgress) {
					t.Fatalf("ok=%t err=%v captures=%d", ok, err, d.captures)
				}
				switch mode {
				case "success":
					if !ok || err != nil {
						t.Fatalf("success: ok=%t err=%v", ok, err)
					}
				case "security":
					if ok || err == nil || !strings.Contains(err.Error(), "user action required: anomaly verification") {
						t.Fatalf("security: ok=%t err=%v", ok, err)
					}
				case "cancel":
					if ok || !errors.Is(err, context.Canceled) {
						t.Fatalf("cancel: ok=%t err=%v", ok, err)
					}
				}
			})
		}
	}
}

func TestMapWaitResetsForActualPageChangeAndNewWait(t *testing.T) {
	for _, want := range []bool{true, false} {
		t.Run(fmt.Sprint(want), func(t *testing.T) {
			e, d := mapWaitEngine()
			d.blocks = func(n int) []bridge.TextBlock {
				text := "World"
				if n >= 3 {
					text = "Loading destination"
				}
				if !want {
					text += " Map"
				}
				return mapWaitText(text)
			}
			condition := recipe.Condition{ROI: "status", Contains: "Map"}
			ok, err := e.waitCondition(context.Background(), condition, want, time.Second)
			if ok || !errors.Is(err, ErrConditionNoProgress) || d.captures != 5 {
				t.Fatalf("first wait: ok=%t err=%v captures=%d", ok, err, d.captures)
			}
			ok, err = e.waitCondition(context.Background(), condition, want, time.Second)
			if ok || !errors.Is(err, ErrConditionNoProgress) || d.captures != 8 {
				t.Fatalf("new wait inherited progress: ok=%t err=%v captures=%d", ok, err, d.captures)
			}
		})
	}
}

func TestMapWaitDoesNotInheritOrReplaceNormalWaitProgress(t *testing.T) {
	e, d := mapWaitEngine()
	d.blocks = func(int) []bridge.TextBlock { return mapWaitText("Waiting") }
	condition := recipe.Condition{ROI: "status", Equals: "Ready"}
	e.Runner.BeginConditionWait()
	for range 2 {
		if _, err := e.Runner.EvaluateCondition(context.Background(), condition); err != nil {
			t.Fatal(err)
		}
	}
	ok, err := e.waitCondition(context.Background(), condition, true, time.Second)
	if ok || !errors.Is(err, ErrConditionNoProgress) || d.captures != 5 {
		t.Fatalf("map inherited old progress: ok=%t err=%v captures=%d", ok, err, d.captures)
	}
	if _, err = e.Runner.EvaluateCondition(context.Background(), condition); !errors.Is(err, ErrConditionNoProgress) || d.captures != 6 {
		t.Fatalf("map reset normal progress: err=%v captures=%d", err, d.captures)
	}
	if err = e.Runner.Step(context.Background(), pendingWait()); !errors.Is(err, ErrConditionNoProgress) || d.captures != 9 {
		t.Fatalf("new macro wait did not reset: err=%v captures=%d", err, d.captures)
	}
}

func TestMapWaitAlreadyCancelledDoesNotObserve(t *testing.T) {
	e, d := mapWaitEngine()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ok, err := e.waitCondition(ctx, recipe.Condition{ROI: "status", Contains: "Map"}, false, time.Second)
	if ok || !errors.Is(err, context.Canceled) || d.captures != 0 {
		t.Fatalf("ok=%t err=%v captures=%d", ok, err, d.captures)
	}
}

func TestMapWaitCustomObserverUsesTargetDirectionAndFreshSafety(t *testing.T) {
	for _, want := range []bool{true, false} {
		for _, mode := range []string{"stuck", "success", "security", "cancel"} {
			t.Run(fmt.Sprintf("want=%t/%s", want, mode), func(t *testing.T) {
				r := menuRecipe(safetyEscalation())
				r.Escalation.NoChangeRepeats = 3
				r.Perception.ROIs["status"] = recipe.ROI{Type: "screen_text", Rect: [4]float64{0, 0, 1, 1}}
				d := &freshTextDriver{Driver: sim.New(nil, 1), blocks: func(n int) []bridge.TextBlock {
					if mode == "security" && n == 3 {
						return mapWaitText("verify")
					}
					return mapWaitText("Waiting")
				}}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if mode == "cancel" {
					d.onRead = func(n int) {
						if n == 3 {
							cancel()
						}
					}
				}
				calls, begins := 0, 0
				condition := recipe.Condition{ROI: "status", Equals: "Map"}
				runner := &actuator.Runner{Driver: d, BeginConditionWait: func() { begins++ },
					EvaluateCondition: func(_ context.Context, got recipe.Condition) (bool, error) {
						if got.ROI != condition.ROI || got.Equals != condition.Equals {
							t.Fatal("map wait rewrote its predicate")
						}
						calls++
						if mode != "stuck" && calls == 3 {
							return want, nil
						}
						return !want, nil
					}}
				e := &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(r.Navigation), Runner: runner, Realtime: true}
				e.resetEscalation()
				e.configureInterrupts(nil)
				ok, err := e.waitCondition(ctx, condition, want, time.Second)
				if calls != 3 || begins != 1 || d.captures != 3 {
					t.Fatalf("ok=%t err=%v calls=%d begins=%d fresh=%d", ok, err, calls, begins, d.captures)
				}
				switch mode {
				case "stuck":
					if ok || !errors.Is(err, ErrConditionNoProgress) {
						t.Fatalf("stuck: ok=%t err=%v", ok, err)
					}
				case "success":
					if !ok || err != nil {
						t.Fatalf("success: ok=%t err=%v", ok, err)
					}
				case "security":
					if ok || err == nil || !strings.Contains(err.Error(), "user action required: anomaly verification") {
						t.Fatalf("security: ok=%t err=%v", ok, err)
					}
				case "cancel":
					if ok || !errors.Is(err, context.Canceled) {
						t.Fatalf("cancel: ok=%t err=%v", ok, err)
					}
				}
			})
		}
	}
}

func TestMapWaitKeepsParentDeadline(t *testing.T) {
	e, d := mapWaitEngine()
	d.blocks = func(int) []bridge.TextBlock { return mapWaitText("Map") }
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	ok, err := e.waitCondition(ctx, recipe.Condition{ROI: "status", Contains: "Map"}, false, time.Second)
	if ok || !errors.Is(err, context.DeadlineExceeded) || d.captures != 1 {
		t.Fatalf("ok=%t err=%v captures=%d", ok, err, d.captures)
	}
}
