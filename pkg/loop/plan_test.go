package loop

import (
	"context"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/actor"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestEngineTracksMacroTasksAcrossStages(t *testing.T) {
	r := stagedRecipe()
	r.Plan = []recipe.PlanItem{
		{ID: "chores", Title: "Daily chores", Stages: []string{"coffee", "scratch", "video"}, Evidence: "cards complete"},
		{ID: "battery", Title: "Spend battery", Stages: []string{"battery"}},
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	bus := actor.NewBus[Event]()
	defer bus.Close()
	events, unsub := bus.Subscribe(256)
	defer unsub()
	d := &stageDriver{Driver: sim.New(nil, 4), done: map[int]bool{}, confirm: true}
	res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, Bus: bus, MaxTicks: 8}).Run(context.Background())
	if err != nil || !res.Completed {
		t.Fatalf("result=%+v err=%v", res, err)
	}
	if len(res.Plan) != 2 || res.Plan[0].Status != "completed" || res.Plan[1].Status != "completed" || res.Plan[0].Evidence != "cards complete" {
		t.Fatalf("final plan: %+v", res.Plan)
	}
	unsub()
	var plans [][]recipe.PlanStatus
	var messages []string
	for e := range events {
		if e.Kind == "plan" {
			plans = append(plans, e.Plan)
			messages = append(messages, e.Message)
		}
	}
	// Start, three verified stages, and the final completion each publish.
	if len(plans) != 5 {
		t.Fatalf("plan events=%d messages=%v", len(plans), messages)
	}
	if plans[0][0].Status != "in_progress" || plans[0][1].Status != "pending" || messages[0] != "plan 0/2 complete; now: Daily chores" {
		t.Fatalf("initial plan: %+v %q", plans[0], messages[0])
	}
	if plans[3][0].Status != "completed" || plans[3][1].Status != "in_progress" || messages[3] != "plan 1/2 complete; now: Spend battery" {
		t.Fatalf("after chores: %+v %q", plans[3], messages[3])
	}
	if messages[4] != "plan 2/2 complete" {
		t.Fatalf("final message: %q", messages[4])
	}
}
