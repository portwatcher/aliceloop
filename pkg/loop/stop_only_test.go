package loop

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/planner"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// A configured planner must stay silent when the recipe or the run asks for
// stop-only escalation; the model server fails the test if it is reached.
func TestStopOnlyEscalationNeverAsksTheConfiguredPlanner(t *testing.T) {
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("recovery planner was called under stop_only")
		http.Error(w, "unexpected", 500)
	}))
	defer model.Close()
	p := &planner.Planner{BaseURL: model.URL, Model: "local"}
	run := func(esc *recipe.Escalation, noRecovery bool) error {
		d := &screenDriver{Driver: sim.New(nil, 4), status: func() string { return "menu" }}
		e := &Engine{Recipe: menuRecipe(esc), Driver: d, Decider: decider.RuleHeuristicDecider{}, Planner: p, NoRecovery: noRecovery, MaxTicks: 40}
		_, err := e.Run(context.Background())
		return err
	}
	err := run(&recipe.Escalation{StageTimeoutMS: 3000, StopOnly: true}, false)
	if err == nil || !strings.Contains(err.Error(), "stopped without recovery (stop_only): stage menu exceeded 3000ms") {
		t.Fatalf("recipe stop_only: %v", err)
	}
	err = run(&recipe.Escalation{StageTimeoutMS: 3000}, true)
	if err == nil || !strings.Contains(err.Error(), "stopped without recovery (stop_only)") {
		t.Fatalf("run --no-recovery: %v", err)
	}
	parsed, err := recipe.Parse([]byte(`version: "1.0"
name: stop_only
target: {driver: sim}
perception: {rois: {status: {rect: [0, 0, 1, 1], type: ocr_text}}}
escalation: {stage_timeout_ms: 1000, stop_only: true}
stages: [{id: menu}]
choices:
  - {id: done, stage: menu, complete: true, when: {roi: status, contains: never}, steps: [{action: key_tap, key: F}]}
`))
	if err != nil || !parsed.Escalation.StopOnly {
		t.Fatalf("stop_only did not parse: %+v %v", parsed, err)
	}
}
