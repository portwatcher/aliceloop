package maaext

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// macroDriver exposes only the TargetDriver interface of the simulator (no
// KeyToggle), so holds go through KeyHold.
type macroDriver struct {
	bridge.TargetDriver
	log []string
	got []bridge.MacroStep
}

func newMacroDriver() *macroDriver {
	return &macroDriver{TargetDriver: sim.New([]recipe.Waypoint{{ID: "a", X: 1}}, 4)}
}

func (d *macroDriver) KeyTap(_ context.Context, k string) error {
	d.log = append(d.log, "tap "+k)
	return nil
}
func (d *macroDriver) KeyHold(_ context.Context, k string, ms int) error {
	d.log = append(d.log, fmt.Sprintf("hold %s %d", k, ms))
	return nil
}
func (d *macroDriver) MouseMoveRel(_ context.Context, dx, dy int) error {
	d.log = append(d.log, fmt.Sprintf("move %d,%d", dx, dy))
	return nil
}

type timedMacroDriver struct{ *macroDriver }

func (d *timedMacroDriver) TimedMacro(_ context.Context, steps []bridge.MacroStep) error {
	d.got = steps
	return nil
}

// unsupportedMacroDriver is a wrapper whose inner driver has no timed macro.
type unsupportedMacroDriver struct{ *macroDriver }

func (d *unsupportedMacroDriver) TimedMacro(context.Context, []bridge.MacroStep) error {
	return bridge.ErrUnsupported
}

// toggleDriver holds keys with down and up events.
type toggleDriver struct{ *macroDriver }

func (d *toggleDriver) KeyDown(_ context.Context, k string) error {
	d.log = append(d.log, "down "+k)
	return nil
}
func (d *toggleDriver) KeyUp(_ context.Context, k string) error {
	d.log = append(d.log, "up "+k)
	return nil
}

func TestDriverControllerMacroAndMove(t *testing.T) {
	d := newMacroDriver()
	c := &DriverController{Driver: d, Ctx: context.Background()}
	if !c.Connect() {
		t.Fatal(c.LastError())
	}
	e, one := 69, 1
	steps := []node.MacroStep{{Key: &e}, {WaitMS: 20}, {Key: &one, HoldMS: 50}}
	start := time.Now()
	if err := c.Macro(nil, steps); err != nil {
		t.Fatal(err)
	}
	if len(d.log) != 2 || d.log[0] != "tap E" || d.log[1] != "hold LMB 50" {
		t.Fatalf("primitive fallback: %v", d.log)
	}
	if time.Since(start) < 20*time.Millisecond {
		t.Fatal("the wait was skipped")
	}
	if err := c.Move(60, 0); err != nil || d.log[2] != "move 60,0" {
		t.Fatalf("move: %v %v", err, d.log)
	}
	// A driver with a timed macro gets the whole sequence at once.
	td := &timedMacroDriver{newMacroDriver()}
	tc := &DriverController{Driver: td, Ctx: context.Background()}
	if !tc.Connect() {
		t.Fatal(tc.LastError())
	}
	if err := tc.Macro(nil, steps); err != nil {
		t.Fatal(err)
	}
	if len(td.got) != 3 || td.got[0].Key != "E" || td.got[1].WaitMS != 20 || td.got[2].HoldMS != 50 || len(td.log) != 0 {
		t.Fatalf("timed macro: %+v log=%v", td.got, td.log)
	}
	// A wrapper without an inner timed macro says so, and the primitives
	// run instead.
	ud := &unsupportedMacroDriver{newMacroDriver()}
	uc := &DriverController{Driver: ud, Ctx: context.Background()}
	if !uc.Connect() {
		t.Fatal(uc.LastError())
	}
	if err := uc.Macro(nil, steps); err != nil || len(ud.log) != 2 {
		t.Fatalf("unsupported timed macro: %v %v", err, ud.log)
	}
	// A driver with KeyToggle holds with down and up around a local wait,
	// and the release follows even a cancelled hold.
	kd := &toggleDriver{newMacroDriver()}
	kc := &DriverController{Driver: kd, Ctx: context.Background()}
	if !kc.Connect() {
		t.Fatal(kc.LastError())
	}
	if err := kc.Macro(nil, steps); err != nil || len(kd.log) != 3 || kd.log[1] != "down LMB" || kd.log[2] != "up LMB" {
		t.Fatalf("toggled hold: %v %v", err, kd.log)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := kc.Macro(ctx, []node.MacroStep{{Key: &one, HoldMS: 5000}})
	if !errors.Is(err, context.Canceled) && err == nil || kd.log[len(kd.log)-1] != "up LMB" {
		t.Fatalf("cancelled hold: %v %v", err, kd.log)
	}
}
