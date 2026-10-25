package loop

import (
	"context"
	"errors"
	"image"
	"reflect"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type terminalDriver struct {
	*screenDriver
	phase                       string
	late, noDialog, verifyFirst bool
	closed                      bool
	failureDelay                int
	verifyAfterEscape           bool
}

func (d *terminalDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	if d.phase == "transition" {
		d.failureDelay--
		if d.failureDelay <= 0 {
			d.phase = "failed"
		}
	}
	if d.late && d.captures >= 1 && d.phase == "ready" {
		d.phase = "low ready"
	}
	if d.verifyFirst && d.captures == 1 {
		d.phase = "low verify"
	}
	return d.screenDriver.Screencap(ctx)
}
func (d *terminalDriver) KeyTap(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.keys = append(d.keys, key)
	switch key {
	case "ESC":
		if d.verifyAfterEscape {
			d.phase = "verify"
		} else if d.noDialog {
			d.phase = "unknown"
		} else {
			d.phase = "confirm"
		}
	case "ENTER":
		if d.failureDelay > 0 {
			d.phase = "transition"
		} else {
			d.phase = "failed"
		}
	case "EXIT":
		d.phase = "outside"
	}
	return nil
}
func (d *terminalDriver) Close() error { d.closed = true; return nil }

func terminalRecipe() *recipe.Recipe {
	r := menuRecipe(safetyEscalation())
	r.Stages = []recipe.Stage{{ID: "work", Until: &recipe.Condition{ROI: "status", Equals: "won"}}}
	wait := func(text string) recipe.Step {
		return recipe.Step{Action: "wait_until", Until: &recipe.Condition{ROI: "status", Contains: text}, TimeoutMS: 100}
	}
	r.Choices = []recipe.Choice{
		{ID: "retreat", Reflex: true, StopAfter: true, StopTimeoutMS: 1000, When: &recipe.Condition{ROI: "status", Contains: "low"}, Steps: []recipe.Step{
			keyTap("ESC"), wait("confirm"), keyTap("ENTER"), wait("failed"), keyTap("EXIT"), wait("outside"),
		}},
		{ID: "work", When: &recipe.Condition{ROI: "status", Contains: "ready"}, Steps: []recipe.Step{wait("ready"), keyTap("E")}},
	}
	r.Defaults()
	return r
}

func terminalEngine(r *recipe.Recipe, phase string) (*Engine, *terminalDriver) {
	d := &terminalDriver{screenDriver: &screenDriver{Driver: sim.New(nil, 1)}, phase: phase}
	d.status = func() string { return d.phase }
	e := &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 8}
	return e, d
}

func TestTerminalReflexFinishesChainThenStopsWithoutCompletion(t *testing.T) {
	for _, late := range []bool{false, true} {
		e, d := terminalEngine(terminalRecipe(), "low ready")
		if late {
			d.phase, d.late = "ready", true
		}
		res, err := e.Run(context.Background())
		if !errors.Is(err, ErrReflexStopped) || res.Completed || res.StagesCompleted != 0 || res.Recoveries != 0 || res.Reflexes != 1 || !d.closed || !reflect.DeepEqual(d.keys, []string{"ESC", "ENTER", "EXIT"}) {
			t.Fatalf("late=%t result=%+v err=%v keys=%v closed=%v", late, res, err, d.keys, d.closed)
		}
		if d.phase != "outside" || !e.Runner.CheckAfterWait {
			t.Fatal("missing observed final state or post-wait reflex check")
		}
	}
}

func TestTerminalReflexTimeoutCannotReturnToWork(t *testing.T) {
	for _, late := range []bool{false, true} {
		e, d := terminalEngine(terminalRecipe(), "low ready")
		d.noDialog = true
		if late {
			d.phase, d.late = "ready", true
		}
		res, err := e.Run(context.Background())
		if !errors.Is(err, ErrReflexStopped) || !errors.Is(err, actuator.ErrConditionTimeout) || res.Completed || res.Ticks != 1 || res.Recoveries != 0 || !reflect.DeepEqual(d.keys, []string{"ESC"}) {
			t.Fatalf("late=%t result=%+v err=%v keys=%v", late, res, err, d.keys)
		}
	}
}

func TestTerminalReflexFreshSafetyBeforeFirstCleanupInput(t *testing.T) {
	e, d := terminalEngine(terminalRecipe(), "low ready")
	d.verifyFirst = true
	res, err := e.Run(context.Background())
	if !errors.Is(err, ErrReflexStopped) || !strings.Contains(err.Error(), "user action required: anomaly verification") || res.Completed || len(d.keys) != 0 {
		t.Fatalf("result=%+v err=%v keys=%v", res, err, d.keys)
	}
}

func TestTerminalReflexWaitsForExitPageAndKeepsMidCleanupSecurity(t *testing.T) {
	for _, security := range []bool{false, true} {
		e, d := terminalEngine(terminalRecipe(), "low ready")
		e.Realtime = true
		d.failureDelay, d.verifyAfterEscape = 4, security
		res, err := e.Run(context.Background())
		want := []string{"ESC", "ENTER", "EXIT"}
		if security {
			want = []string{"ESC"}
		}
		if !errors.Is(err, ErrReflexStopped) || res.Completed || !reflect.DeepEqual(d.keys, want) {
			t.Fatalf("security=%t result=%+v err=%v keys=%v", security, res, err, d.keys)
		}
		if security && !strings.Contains(err.Error(), "user action required") {
			t.Fatal(err)
		}
		if !security && d.phase != "outside" {
			t.Fatal("exited before observed page")
		}
	}
}
