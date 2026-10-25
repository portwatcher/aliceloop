package loop

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type decisionFixture struct {
	*sim.Driver
	stale atomic.Bool
	keys  []string
}

func (d *decisionFixture) RecognizeROI(context.Context, image.Image, [4]float64, string) (string, []bridge.TextBlock, error) {
	if d.stale.Load() {
		return "Gone", nil, nil
	}
	return "Ready", nil, nil
}
func (d *decisionFixture) KeyTap(_ context.Context, key string) error {
	d.keys = append(d.keys, key)
	return nil
}

func TestDecisionsActuallyChoosesAmongMatchingGuardsAndRejectsStaleChoice(t *testing.T) {
	for _, stale := range []bool{false, true} {
		t.Run(map[bool]string{false: "fresh", true: "changed screen"}[stale], func(t *testing.T) {
			d := &decisionFixture{Driver: sim.New(nil, 4)}
			calls := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var body struct {
					Model     string
					Questions []struct{ Choices []struct{ Value string } }
				}
				json.NewDecoder(r.Body).Decode(&body)
				if r.URL.Path != "/decisions" || body.Model != "gpt-6-luna" || len(body.Questions[0].Choices) != 2 {
					t.Error("factory did not route eligible candidates to Decisions")
				}
				d.stale.Store(stale)
				w.Write([]byte(`{"answers":[{"type":"choice","name":"action","choice":"b","probabilities":[{"value":"a","probability":0},{"value":"b","probability":1}]}]}`))
			}))
			defer s.Close()
			r := &recipe.Recipe{Version: "1.0", Name: "decision_fixture", Target: recipe.Target{Driver: "sim", Platform: "android", ScreenWidth: 640, ScreenHeight: 360}, Perception: recipe.Perception{ROIs: map[string]recipe.ROI{"menu": {Type: "ocr_text", Rect: [4]float64{0, 0, 1, 1}}}}, Choices: []recipe.Choice{
				{ID: "a", Description: "first option", When: &recipe.Condition{ROI: "menu", Contains: "Ready"}, Steps: []recipe.Step{{Action: "key_tap", Key: "A"}}},
				{ID: "b", Description: "preferred option", When: &recipe.Condition{ROI: "menu", Contains: "Ready"}, Steps: []recipe.Step{{Action: "key_tap", Key: "B"}}},
				{ID: "invalid", When: &recipe.Condition{ROI: "menu", Contains: "Missing"}, Steps: []recipe.Step{{Action: "key_tap", Key: "X"}}},
			}}
			r.Defaults()
			r.Goal = &recipe.Condition{ROI: "menu", Contains: "Finished"}
			eng := &Engine{Recipe: r, Driver: d, Decider: NewDecider(config.Config{BaseURL: s.URL, Model: "gpt-6-astra", DecisionProvider: "openai_decisions", DecisionModel: "gpt-6-luna"}, func(err error) { t.Errorf("unexpected fallback: %v", err) }), MaxTicks: 1}
			_, err := eng.Run(context.Background())
			if !errors.Is(err, ErrTickLimit) || calls != 1 {
				t.Fatalf("loop err=%v calls=%d", err, calls)
			}
			if stale {
				if len(d.keys) != 0 {
					t.Fatal("executed stale action")
				}
			} else if len(d.keys) != 1 || d.keys[0] != "B" {
				t.Fatalf("model choice did not reach actuator: %+v", d.keys)
			}
		})
	}
}

func TestDecisionEligibilityKeepsReflexAndCompletionLocal(t *testing.T) {
	e := &Engine{Decider: decider.Fallback{Primary: decider.OpenAIDecisionsDecider{}}}
	guard := &recipe.Condition{ROI: "menu", NotEmpty: true}
	state := blackboard.WorldState{ROIReadings: map[string]string{"menu": "Ready"}}
	choices := []recipe.Choice{{ID: "a", When: guard}, {ID: "done", When: guard, Complete: true}, {ID: "reflex", When: guard, Reflex: true}, {ID: "wait"}}
	if got := e.eligibleChoices(choices, state); len(got) != 1 || got[0].ID != "reflex" {
		t.Fatalf("reflex not first: %+v", got)
	}
	choices = append(choices[:2], choices[3:]...)
	if got := e.eligibleChoices(choices, state); len(got) != 1 || got[0].ID != "done" {
		t.Fatalf("observed completion not local: %+v", got)
	}
}
