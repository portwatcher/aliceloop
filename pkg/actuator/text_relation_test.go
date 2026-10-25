package actuator

import (
	"context"
	"errors"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestTextRelationNeverFallsBackAndRechecksEachRepeat(t *testing.T) {
	d := sim.New(nil, 1)
	r := Runner{Driver: d, LocateText: func(context.Context, string, string) (bridge.TextBlock, error) {
		t.Fatal("relation ignored by unguarded locator")
		return bridge.TextBlock{}, nil
	}}
	s := recipe.Step{Action: "tap_text", Text: "Make", ROI: "screen", TextRelation: &recipe.TextRelation{Below: "Materials"}, Repeat: 2}
	if err := r.Step(context.Background(), s); err == nil || len(d.Taps()) != 0 {
		t.Fatalf("missing locator accepted: %v taps=%v", err, d.Taps())
	}
	reads := 0
	missing := errors.New("anchor disappeared")
	r.LocateGuardedText = func(_ context.Context, got recipe.Step) (bridge.TextBlock, error) {
		reads++
		if got.TextRelation == nil || got.TextRelation.Below != "Materials" {
			t.Fatal("relation not propagated")
		}
		if reads == 2 {
			return bridge.TextBlock{}, missing
		}
		return bridge.TextBlock{Text: "Make", X: 100, Y: 100, W: 50, H: 30}, nil
	}
	if err := r.Step(context.Background(), s); !errors.Is(err, missing) || reads != 2 || len(d.Taps()) != 1 {
		t.Fatalf("repeat reused a previous authorization: %v reads=%d taps=%v", err, reads, d.Taps())
	}
}
