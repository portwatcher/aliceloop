package win32

import (
	"context"
	"errors"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Without its window, Foreground sends nothing to the wrapped driver.
func TestForegroundRefusesInputWithoutItsWindow(t *testing.T) {
	inner := sim.New([]recipe.Waypoint{{ID: "a", X: 1}}, 4)
	ctx := context.Background()
	if err := inner.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	f := &Foreground{TargetDriver: inner, Title: "aliceloop test window that does not exist 7f3a"}
	if err := f.Tap(ctx, 1, 1); err == nil {
		t.Fatal("tap without the target window succeeded")
	}
	if err := f.KeyTap(ctx, "F"); err == nil {
		t.Fatal("key without the target window succeeded")
	}
	if _, _, err := f.Screencap(ctx); err != nil {
		t.Fatalf("captures need no focus: %v", err)
	}
	// The wrapped simulator has no timed macro: the wrapper says so before
	// activating, so the caller falls back to primitives.
	if err := f.TimedMacro(ctx, []bridge.MacroStep{{Key: "E"}}); !errors.Is(err, bridge.ErrUnsupported) {
		t.Fatalf("timed macro without an inner one: %v", err)
	}
	// A wrapped driver with one gets the whole macro, after activation,
	// which fails here without the window: nothing is forwarded.
	timed := &timedSim{Driver: inner}
	g := &Foreground{TargetDriver: timed, Title: f.Title}
	if err := g.TimedMacro(ctx, []bridge.MacroStep{{Key: "E"}}); err == nil || errors.Is(err, bridge.ErrUnsupported) || timed.got != 0 {
		t.Fatalf("timed macro without the target window: %v got=%d", err, timed.got)
	}
}

type timedSim struct {
	*sim.Driver
	got int
}

func (d *timedSim) TimedMacro(_ context.Context, steps []bridge.MacroStep) error {
	d.got += len(steps)
	return nil
}
