package maaext

import (
	"context"
	"image"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// wheelSpy is the simulator menu with a wheel that records where it turned.
type wheelSpy struct {
	*sim.Menu
	mu      sync.Mutex
	at      []*image.Point
	notches []int
}

func (s *wheelSpy) Wheel(ctx context.Context, at *image.Point, notches int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if at != nil {
		p := *at
		at = &p
	}
	s.at, s.notches = append(s.at, at), append(s.notches, notches)
	return ctx.Err()
}

// TestScrollActionTurnsTheWheelAtItsTarget runs a recipe's Scroll action
// through Maa on a window twice the recipe's client size: the wheel turns
// at the target, mapped onto the window, not wherever the last click left
// the cursor (2026-12-08: ZZZ's simulation list never scrolled because the
// cursor was on the side menu). A wheel turn without a target turns where
// the cursor is.
func TestScrollActionTurnsTheWheelAtItsTarget(t *testing.T) {
	rt := testRuntime(t, IdleLogDir())
	menu := sim.GenshinMenu()
	menu.Scale = 2
	spy := &wheelSpy{Menu: menu}
	b := recipe.MenuChain()
	b.Nodes = append(b.Nodes, recipe.Node{Name: "Wheel.Probe",
		Recognition: recipe.Recognition{Type: recipe.DirectHit},
		Action:      recipe.Action{Type: recipe.Scroll, Target: &recipe.Target{Rect: &[4]int{100, 50, 20, 20}}, DY: -240}})
	dir := filepath.Join(t.TempDir(), "recipe")
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := recipe.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	dc := &DriverController{Driver: spy, Ctx: ctx}
	w, err := OpenWorkbench(WorkbenchOptions{Runtime: rt, Custom: dc})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.Load(dir, loaded.Catalog(), loaded, []int{640, 360}); err != nil {
		t.Fatal(err)
	}
	run, err := evidence.Open(t.TempDir(), "wheel", evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close()
	task, err := w.RunEntry(ctx, "Wheel.Probe", true, run)
	if err != nil || !task.Success {
		t.Fatalf("run: %v %+v", err, task)
	}
	spy.mu.Lock()
	at, notches := spy.at, spy.notches
	spy.mu.Unlock()
	if len(at) != 1 || at[0] == nil || notches[0] != 2 {
		t.Fatalf("wheel turns %v notches %v, want one of 2 notches at the target", at, notches)
	}
	// The target [100,50,20,20] of the 640x360 client is [200,100,40,40] on
	// the 1280x720 window.
	if p := *at[0]; p.X < 200 || p.X > 240 || p.Y < 100 || p.Y > 140 {
		t.Fatalf("wheel at %v, want inside the window's [200,100,40,40]", p)
	}
	if !dc.Scroll(0, 120) {
		t.Fatal(dc.LastError())
	}
	spy.mu.Lock()
	defer spy.mu.Unlock()
	if len(spy.at) != 2 || spy.at[1] != nil || spy.notches[1] != -1 {
		t.Fatalf("a wheel turn without a target: at %v notches %v, want at the cursor, one notch up", spy.at[1:], spy.notches[1:])
	}
}
