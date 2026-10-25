package actuator

import (
	"context"
	"errors"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// chargedAttack holds LMB until the charge bar ROI reads full.
func chargedAttack(timeoutMS int) recipe.Choice {
	return recipe.Choice{ID: "charged_attack", Steps: []recipe.Step{
		{Action: "mouse_down"},
		{Action: "wait_until", Until: &recipe.Condition{ROI: "charge_bar_top", NotEmpty: true}, TimeoutMS: timeoutMS},
		{Action: "mouse_up", Key: "LMB"},
		{Action: "key_tap", Key: "E"},
	}}
}

func TestMouseButtonHeldUntilObservedAndReleasedOnEveryExit(t *testing.T) {
	for _, scenario := range []string{"filled", "timeout", "interrupt"} {
		t.Run(scenario, func(t *testing.T) {
			d := &heldDriver{Driver: sim.New(nil, 4), held: map[string]bool{}}
			checks, heldWhileWaiting := 0, true
			stop := errors.New("flash appeared")
			r := Runner{Driver: d, Realtime: true, PollInterval: time.Millisecond, EvaluateCondition: func(context.Context, recipe.Condition) (bool, error) {
				checks++
				heldWhileWaiting = heldWhileWaiting && d.held["LMB"]
				return scenario == "filled" && checks >= 3, nil
			}}
			if scenario == "interrupt" {
				r.DuringStep = func(context.Context) error { return stop }
			}
			timeout := 500
			if scenario == "timeout" {
				timeout = 15
			}
			err := r.Execute(context.Background(), chargedAttack(timeout))
			switch scenario {
			case "filled":
				if err != nil || checks != 3 || d.taps != 1 {
					t.Fatalf("hold did not end on the observation: checks=%d taps=%d err=%v", checks, d.taps, err)
				}
			case "timeout":
				if !errors.Is(err, ErrConditionTimeout) || d.taps != 0 {
					t.Fatalf("follow-up ran without the observation: taps=%d err=%v", d.taps, err)
				}
			case "interrupt":
				if !errors.Is(err, stop) || checks != 1 || d.taps != 0 {
					t.Fatalf("interrupt: checks=%d taps=%d err=%v", checks, d.taps, err)
				}
			}
			if !heldWhileWaiting || checks == 0 {
				t.Fatal("LMB was not held while the bar was observed")
			}
			if len(d.held) != 0 {
				t.Fatalf("mouse button remained held: %v", d.held)
			}
		})
	}
}

type wheelCall struct {
	at      *image.Point
	notches int
}

type wheelDriver struct {
	*inputLog
	wheels []wheelCall
}

func (d *wheelDriver) Wheel(_ context.Context, at *image.Point, notches int) error {
	d.wheels = append(d.wheels, wheelCall{at, notches})
	return nil
}

func TestWheelTurnsOneNotchAtATimeAtScaledPosition(t *testing.T) {
	d := &wheelDriver{inputLog: &inputLog{}}
	r := Runner{Driver: d, Humanizer: NewHumanizer(3), ReferenceSize: image.Pt(1920, 1080), FrameSize: image.Pt(960, 540)}
	if err := r.Step(context.Background(), recipe.Step{Action: "wheel", DY: -3, X: 1000, Y: 600}); err != nil {
		t.Fatal(err)
	}
	if len(d.wheels) != 3 {
		t.Fatalf("wheel calls=%+v", d.wheels)
	}
	for _, w := range d.wheels {
		if w.notches != -1 || w.at == nil || w.at.X < 497 || w.at.X > 503 || w.at.Y < 297 || w.at.Y > 303 {
			t.Fatalf("notch %+v at %v", w, w.at)
		}
	}
	d.wheels = nil
	if err := r.Step(context.Background(), recipe.Step{Action: "wheel", DY: 2}); err != nil {
		t.Fatal(err)
	}
	if len(d.wheels) != 2 || d.wheels[0].at != nil || d.wheels[1].notches != 1 {
		t.Fatalf("cursor wheel calls=%+v", d.wheels)
	}
	err := (&Runner{Driver: &inputLog{}}).Step(context.Background(), recipe.Step{Action: "wheel", DY: 1})
	if err == nil || !strings.Contains(err.Error(), "does not support wheel") {
		t.Fatalf("driver without a wheel: %v", err)
	}
}

func TestWheelChecksInterruptsBetweenNotches(t *testing.T) {
	d := &wheelDriver{inputLog: &inputLog{}}
	stop := errors.New("popup appeared")
	r := Runner{Driver: d, Realtime: true, Humanizer: NewHumanizer(1), PollInterval: time.Millisecond,
		DuringStep: func(context.Context) error { return stop }}
	err := r.Execute(context.Background(), recipe.Choice{ID: "scroll", Steps: []recipe.Step{{Action: "wheel", DY: 5, IntervalMS: 100}}})
	if !errors.Is(err, stop) || len(d.wheels) != 1 {
		t.Fatalf("scrolled past an interrupt: wheels=%d err=%v", len(d.wheels), err)
	}
}

func TestTraceKeepsMouseButtonsAndWheel(t *testing.T) {
	d := &wheelDriver{inputLog: &inputLog{}}
	var traced []recipe.Step
	r := Runner{Driver: d, Humanizer: NewHumanizer(5), Trace: func(s recipe.Step) { traced = append(traced, s) }}
	err := r.Execute(context.Background(), recipe.Choice{ID: "mixed", Steps: []recipe.Step{{Action: "mouse_down", Key: "RMB"}, {Action: "wheel", DY: -2, IntervalMS: 30}, {Action: "mouse_up", Key: "RMB"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(traced) != 3 || traced[1].Action != "wheel" || traced[1].DY != -2 || traced[1].Timing != "exact" {
		t.Fatalf("traced=%+v", traced)
	}
	if strings.Join(d.calls, "|") != "down RMB|up RMB" {
		t.Fatalf("calls=%v", d.calls)
	}
	if err := recipe.ValidateTapeSteps(traced); err != nil {
		t.Fatal(err)
	}
}
