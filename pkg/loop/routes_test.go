package loop

import (
	"context"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func routeRecipe() *recipe.Recipe {
	r := &recipe.Recipe{Version: "1.0", Name: "bench", Target: recipe.Target{Driver: "sim"}, Perception: recipe.Perception{ROIs: map[string]recipe.ROI{
		"prompt": {Rect: [4]float64{0, 0, 1, .2}, Type: "ocr_text"},
	}}}
	r.Routes = map[string]recipe.Route{"to_bench": {
		Steps:           []recipe.Step{{Action: "key_hold", Key: "W", DurationMS: 1200}, {Action: "mouse_move_rel", DX: 90, DurationMS: 200}, {Action: "key_hold", Key: "W", DurationMS: 800}},
		Accept:          &recipe.Condition{ROI: "prompt", Contains: "合成"},
		AcceptTimeoutMS: 2000,
	}}
	r.Choices = []recipe.Choice{
		{ID: "craft", Description: "interact", Complete: true, When: &recipe.Condition{ROI: "prompt", Contains: "合成"}, Steps: []recipe.Step{{Action: "key_tap", Key: "F"}}},
		{ID: "walk", Description: "replay the recorded route", Moves: true, Steps: []recipe.Step{{Action: "replay", Route: "to_bench"}}},
	}
	r.Defaults()
	return r
}

func TestReplayedRouteCompletesOnlyWhenPromptAppears(t *testing.T) {
	d := &screenDriver{Driver: sim.New(nil, 4)}
	holds := 0
	d.status = func() string {
		if holds >= 2 {
			return "F 合成"
		}
		return ""
	}
	drv := &countingDriver{screenDriver: d, onHold: func() { holds++ }}
	res, err := (&Engine{Recipe: routeRecipe(), Driver: drv, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 10}).Run(context.Background())
	if err != nil || !res.Completed || strings.Join(d.keys, "|") != "hold W|hold W|F" {
		t.Fatalf("res=%+v err=%v keys=%v", res, err, d.keys)
	}
}

func TestFailedReplaysEscalateAfterTwoAttempts(t *testing.T) {
	d := &screenDriver{Driver: sim.New(nil, 4), status: func() string { return "" }}
	res, err := (&Engine{Recipe: routeRecipe(), Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 10}).Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "recovery needs a configured planner: route replay failed 2 times") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if res.Completed || res.Ticks != 3 || strings.Join(d.keys, "|") != "hold W|hold W|hold W|hold W" {
		t.Fatalf("route failures were not bounded: res=%+v keys=%v", res, d.keys)
	}
}

type countingDriver struct {
	*screenDriver
	onHold func()
}

func (d *countingDriver) KeyHold(ctx context.Context, key string, ms int) error {
	if d.onHold != nil {
		d.onHold()
	}
	return d.screenDriver.KeyHold(ctx, key, ms)
}
