package loop

import (
	"context"
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// A transition can show only an account label, irrelevant controls or no text.
// None authorizes a tap, even when it is the sole candidate or a recipe has an
// unguarded fallback. The fixture decider must never be called.
func TestUIExplicitPathWaitStopsWithoutInputs(t *testing.T) {
	for _, text := range []string{"", "UID:000000000", "Unrelated control"} {
		for _, configured := range []bool{false, true} {
			for _, fallback := range []bool{false, true} {
				t.Run(fmt.Sprintf("text=%q/configured=%t/fallback=%t", text, configured, fallback), func(t *testing.T) {
					r := MenuChainRecipe()
					if !configured {
						r.Escalation = nil
					}
					if fallback {
						r.Choices = []recipe.Choice{{ID: "unrelated_fallback", Stage: r.Stages[0].ID, Description: "An unguarded fallback must not run", Fallback: true, Complete: true,
							Steps: []recipe.Step{{Action: "tap", X: 40, Y: 40}}}}
					}
					var buttons []sim.MenuButton
					if text != "" {
						buttons = []sim.MenuButton{{Text: text, X: 40, Y: 40, To: "unexpected"}}
					}
					m := sim.NewMenu(map[string][]sim.MenuButton{"loading": buttons}, "loading")
					d := &alternatingUI{}
					result, err := runMenu(t, r, m, 10, func(e *Engine) { e.Decider = d; e.NoRecovery = true })
					want := "no progress after 3 UI actions"
					if configured {
						want = "no observable change after 3 executions of ui_wait:path"
					}
					visits, taps := m.Visits()
					if result.Completed || err == nil || !strings.Contains(err.Error(), want) || taps != 0 || len(visits) != 1 || d.calls != 0 {
						t.Fatalf("result=%+v err=%v taps=%d visits=%v decisions=%d", result, err, taps, visits, d.calls)
					}
				})
			}
		}
	}
}

func TestUIExplicitPathResumesWhenLabelAppears(t *testing.T) {
	for _, blank := range []bool{false, true} {
		for _, configured := range []bool{false, true} {
			t.Run(fmt.Sprintf("blank=%t/configured=%t", blank, configured), func(t *testing.T) {
				r := MenuChainRecipe()
				if !configured {
					r.Escalation = nil
				}
				e := &Engine{Recipe: r, Blackboard: blackboard.New(r.Navigation), Runner: &actuator.Runner{FrameSize: image.Pt(800, 600)}}
				e.resetEscalation()
				var blocks []bridge.TextBlock
				if !blank {
					blocks = []bridge.TextBlock{{Text: "UID:000000000", X: 600, Y: 550, W: 160, H: 20, Confidence: .99}}
				}
				e.Blackboard.SetBlocks(map[string][]bridge.TextBlock{"screen": blocks})
				observe := func(i int) blackboard.WorldState {
					readings := map[string]string{"screen": ""}
					for _, b := range blocks {
						readings["screen"] += b.Text + "\n"
					}
					state := e.Blackboard.Observe(readings, time.Unix(int64(i), 0))
					if problem, _ := e.detectProblem(state, readings, time.Unix(int64(i+1), 0), 0, nil); problem != "" {
						t.Fatalf("observation %d: %s", i, problem)
					}
					return state
				}
				for i := 0; i < 3; i++ {
					a, problem, err := e.uiAction(context.Background(), observe(i), nil, nil)
					if err != nil || problem != "" || a == nil || !a.uiWait || a.block != nil {
						t.Fatalf("wait %d: action=%+v problem=%q err=%v", i, a, problem, err)
					}
					if err = e.perform(context.Background(), a); err != nil {
						t.Fatal(err)
					}
					e.noteExecuted(a.choice, true)
				}
				blocks = append(blocks, bridge.TextBlock{Text: "传送", X: 400, Y: 300, W: 100, H: 30, Confidence: .99})
				e.Blackboard.SetBlocks(map[string][]bridge.TextBlock{"screen": blocks})
				a, problem, err := e.uiAction(context.Background(), observe(3), nil, nil)
				if err != nil || problem != "" || a == nil || a.block == nil || a.block.Text != "传送" || e.ui.repeats != 0 {
					t.Fatalf("did not resume on a verified path label: action=%+v problem=%q err=%v repeats=%d", a, problem, err, e.ui.repeats)
				}
				if len(e.ui.tapped) != 0 {
					t.Fatalf("waits were recorded as taps: %v", e.ui.tapped)
				}
			})
		}
	}
}

func TestUIExplicitPathWaitPreservesNumericProgress(t *testing.T) {
	r := MenuChainRecipe()
	r.Escalation = nil
	r.Perception.ROIs["quantity"] = recipe.ROI{Type: "ocr_number"}
	e := &Engine{Recipe: r, Blackboard: blackboard.New(r.Navigation), Runner: &actuator.Runner{FrameSize: image.Pt(800, 600)}}
	e.resetEscalation()
	e.Blackboard.SetBlocks(map[string][]bridge.TextBlock{"screen": {{Text: "Loading", Confidence: .99, X: 20, Y: 20, W: 120, H: 24}}})
	for i := 0; i < 7; i++ {
		readings := map[string]string{"screen": "Loading", "quantity": fmt.Sprint(i)}
		state := e.Blackboard.Observe(readings, time.Unix(int64(i), 0))
		if problem, _ := e.detectProblem(state, readings, time.Unix(int64(i+1), 0), 0, nil); problem != "" {
			t.Fatal(problem)
		}
		a, problem, err := e.uiAction(context.Background(), state, nil, nil)
		if err != nil || problem != "" || a == nil || !a.uiWait || e.ui.repeats != 0 {
			t.Fatalf("numeric progress ignored: action=%+v problem=%q err=%v repeats=%d", a, problem, err, e.ui.repeats)
		}
		if err = e.perform(context.Background(), a); err != nil {
			t.Fatal(err)
		}
		e.noteExecuted(a.choice, true)
	}
}

func TestUIExplicitPathKeepsGuardPriority(t *testing.T) {
	r := MenuChainRecipe()
	r.Choices = []recipe.Choice{{ID: "observed_guard", Stage: r.Stages[0].ID, Description: "Handle an explicit observed guard", Complete: true,
		When: &recipe.Condition{ROI: "screen", Contains: "Guard cue"}, Steps: []recipe.Step{{Action: "wait", DurationMS: 1}}}}
	m := sim.NewMenu(map[string][]sim.MenuButton{"guard": {{Text: "Guard cue", X: 20, Y: 20}}}, "guard")
	d := &alternatingUI{}
	result, err := runMenu(t, r, m, 2, func(e *Engine) { e.Decider = d; e.NoRecovery = true })
	if _, taps := m.Visits(); err != nil || !result.Completed || taps != 0 || d.calls != 0 {
		t.Fatalf("guard was replaced by a path wait: result=%+v err=%v taps=%d decisions=%d", result, err, taps, d.calls)
	}
}
