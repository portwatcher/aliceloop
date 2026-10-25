package actuator

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type heldDriver struct {
	*sim.Driver
	held map[string]bool
	taps int
}

func (d *heldDriver) KeyDown(_ context.Context, key string) error { d.held[key] = true; return nil }
func (d *heldDriver) KeyUp(_ context.Context, key string) error   { delete(d.held, key); return nil }
func (d *heldDriver) KeyTap(_ context.Context, _ string) error    { d.taps++; return nil }

func TestInterruptDuringBlockingPrimitives(t *testing.T) {
	for _, step := range []recipe.Step{
		{Action: "wait", DurationMS: 750},
		{Action: "mouse_hold", Key: "LMB", DurationMS: 750},
		{Action: "key_hold", Key: "W", DurationMS: 750},
		{Action: "mouse_click", Repeat: 4, IntervalMS: 150},
	} {
		t.Run(step.Action, func(t *testing.T) {
			d := &heldDriver{Driver: sim.New(nil, 4), held: map[string]bool{}}
			stop := errors.New("flash appeared")
			checks := 0
			r := Runner{Driver: d, Realtime: true, Humanizer: NewHumanizer(1), PollInterval: time.Millisecond,
				DuringStep: func(context.Context) error { checks++; return stop }}
			err := r.Execute(context.Background(), recipe.Choice{ID: "combo", Steps: []recipe.Step{{Action: "key_down", Key: "D"}, step, {Action: "key_tap", Key: "E"}}})
			if !errors.Is(err, stop) || checks != 1 {
				t.Fatalf("interrupt=%v checks=%d", err, checks)
			}
			if len(d.held) != 0 {
				t.Fatalf("keys remained held: %v", d.held)
			}
			if step.Action == "mouse_click" && d.taps != 1 {
				t.Fatalf("continued clicks after interrupt: %d", d.taps)
			}
			if step.Action != "mouse_click" && d.taps != 0 {
				t.Fatal("executed input after interrupt")
			}
		})
	}
}
