package maaext

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type macroDriver struct {
	*sim.Driver
	log []string
	got []bridge.MacroStep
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

func TestDriverControllerMacroAndMove(t *testing.T) {
	d := &macroDriver{Driver: sim.New([]recipe.Waypoint{{ID: "a", X: 1}}, 4)}
	c := &DriverController{Driver: d, Ctx: context.Background()}
	if !c.Connect() {
		t.Fatal(c.LastError())
	}
	e, one := 69, 1
	steps := []node.MacroStep{{Key: &e}, {WaitMS: 20}, {Key: &one, HoldMS: 50}}
	start := time.Now()
	if err := c.Macro(steps); err != nil {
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
	td := &timedMacroDriver{&macroDriver{Driver: sim.New([]recipe.Waypoint{{ID: "a", X: 1}}, 4)}}
	tc := &DriverController{Driver: td, Ctx: context.Background()}
	if !tc.Connect() {
		t.Fatal(tc.LastError())
	}
	if err := tc.Macro(steps); err != nil {
		t.Fatal(err)
	}
	if len(td.got) != 3 || td.got[0].Key != "E" || td.got[1].WaitMS != 20 || td.got[2].HoldMS != 50 || len(td.log) != 0 {
		t.Fatalf("timed macro: %+v log=%v", td.got, td.log)
	}
}
