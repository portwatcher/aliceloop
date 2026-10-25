package actuator

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestCounterWaitsForObservationAndReleasesInput(t *testing.T) {
	for _, available := range []bool{false, true} {
		d := &heldDriver{Driver: sim.New(nil, 4), held: map[string]bool{}}
		checks := 0
		r := Runner{Driver: d, Realtime: true, PollInterval: time.Millisecond, EvaluateCondition: func(context.Context, recipe.Condition) (bool, error) {
			checks++
			return available && checks >= 3, nil
		}}
		choice := recipe.Choice{ID: "dodge_counter", Steps: []recipe.Step{
			{Action: "key_down", Key: "W"},
			{Action: "key_tap", Key: "RMB"},
			{Action: "wait_until", Until: &recipe.Condition{ROI: "counter", Contains: "ready"}, TimeoutMS: 15},
			{Action: "key_tap", Key: "LMB"},
		}}
		if available {
			choice.Steps[2].TimeoutMS = 500
		}
		err := r.Execute(context.Background(), choice)
		if available && (err != nil || d.taps != 2 || checks < 3) {
			t.Fatalf("counter did not wait: taps=%d checks=%d err=%v", d.taps, checks, err)
		}
		if !available && (!errors.Is(err, ErrConditionTimeout) || d.taps != 1) {
			t.Fatalf("counter fired without observation: taps=%d err=%v", d.taps, err)
		}
		if len(d.held) != 0 {
			t.Fatal("held input survived wait completion/timeout")
		}
	}
}

func TestCounterRejectsLateObservationAndCancellation(t *testing.T) {
	r := Runner{Realtime: true, EvaluateCondition: func(context.Context, recipe.Condition) (bool, error) {
		time.Sleep(5 * time.Millisecond)
		return true, nil
	}}
	step := recipe.Step{Action: "wait_until", Until: &recipe.Condition{ROI: "counter", NotEmpty: true}, TimeoutMS: 1}
	if err := r.Step(context.Background(), step); !errors.Is(err, ErrConditionTimeout) {
		t.Fatalf("late cue accepted: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.EvaluateCondition = func(context.Context, recipe.Condition) (bool, error) { cancel(); return true, nil }
	if err := r.Step(ctx, step); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation accepted as cue: %v", err)
	}
}
