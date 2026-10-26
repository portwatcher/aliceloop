package win32

import (
	"context"
	"testing"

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
}
