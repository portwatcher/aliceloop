package loop

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func safetyEscalation() *recipe.Escalation {
	return &recipe.Escalation{Anomalies: []recipe.Anomaly{{ID: "verification", When: recipe.Condition{ROI: "status", Contains: "verify"}, NeedsUser: true}}}
}

func TestScreenSafetyBeforeSuccessfulStageAndGoal(t *testing.T) {
	for _, goal := range []bool{false, true} {
		r := menuRecipe(safetyEscalation())
		if goal {
			r.Stages = nil
			for i := range r.Choices {
				r.Choices[i].Stage = ""
			}
			r.Goal = &recipe.Condition{ROI: "status", Contains: "done"}
		}
		d := &screenDriver{Driver: sim.New(nil, 1), status: func() string { return "done verify" }}
		res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 3}).Run(context.Background())
		if err == nil || !strings.Contains(err.Error(), "user action required: anomaly verification") || res.Completed || res.StagesCompleted != 0 || len(d.keys) != 0 {
			t.Fatalf("goal=%t result=%+v err=%v keys=%v", goal, res, err, d.keys)
		}
	}
}

func safetyInterruptEngine(t *testing.T) (*Engine, *screenDriver) {
	t.Helper()
	r := menuRecipe(safetyEscalation())
	d := &screenDriver{Driver: sim.New(nil, 1), status: func() string { return "done verify" }}
	e := &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(r.Navigation), Runner: &actuator.Runner{Driver: d}}
	e.resetEscalation()
	e.configureInterrupts(nil)
	return e, d
}

func TestScreenSafetyDuringMacroAndSuccessfulWait(t *testing.T) {
	for _, kind := range []string{"before", "during", "wait", "interrupt"} {
		t.Run(kind, func(t *testing.T) {
			e, d := safetyInterruptEngine(t)
			var err error
			switch kind {
			case "before":
				err = e.Runner.BeforeStep(context.Background(), 1, recipe.Step{Action: "key_tap", Key: "F"})
			case "during":
				err = e.Runner.DuringStep(context.Background())
			case "interrupt":
				e.inInterrupt = true
				err = e.Runner.DuringStep(context.Background())
			case "wait":
				err = e.Runner.Execute(context.Background(), recipe.Choice{ID: "wait_then_input", Steps: []recipe.Step{{Action: "wait_until", Until: &recipe.Condition{ROI: "status", Contains: "done"}, TimeoutMS: 100}, {Action: "key_tap", Key: "F"}}})
			}
			if err == nil || !strings.Contains(err.Error(), "user action required: anomaly verification") || len(d.keys) != 0 {
				t.Fatalf("err=%v keys=%v", err, d.keys)
			}
		})
	}
}

func TestScreenSafetyNeedsUserWinsOverRecoverableAnomaly(t *testing.T) {
	e, _ := safetyInterruptEngine(t)
	e.Recipe.Escalation.Anomalies = append([]recipe.Anomaly{{ID: "ordinary", When: recipe.Condition{ROI: "status", NotEmpty: true}}}, e.Recipe.Escalation.Anomalies...)
	e.resetEscalation()
	state := blackboard.WorldState{ROIReadings: map[string]string{"status": "verify"}, Noisy: true}
	problem, needsUser := e.detectProblem(state, state.ROIReadings, time.Now(), 0, nil)
	if problem != "anomaly verification" || !needsUser {
		t.Fatalf("problem=%s needsUser=%t", problem, needsUser)
	}
}

func TestScreenSafetyEarlyRecoverableAnomalyKeepsStageAccounting(t *testing.T) {
	r := menuRecipe(safetyEscalation())
	r.Escalation.Anomalies[0].NeedsUser = false
	d := &screenDriver{Driver: sim.New(nil, 1), status: func() string { return "verify" }}
	var calls int32
	e := &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, Planner: plannerStub(t, &calls), MaxTicks: 1}
	res, err := e.Run(context.Background())
	if !errors.Is(err, ErrTickLimit) || res.Recoveries != 1 || calls != 1 || e.esc.stageKey != "menu" || e.esc.perStage["menu"] != 1 || e.esc.perStage[""] != 0 {
		t.Fatalf("result=%+v err=%v calls=%d stage=%q recoveryCounts=%v", res, err, calls, e.esc.stageKey, e.esc.perStage)
	}
}
