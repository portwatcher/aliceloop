package actuator

import (
	"context"
	"errors"
	"image"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type timedWheelCall struct {
	at       *image.Point
	notches  int
	interval int
}

func copyPoint(at *image.Point) *image.Point {
	if at == nil {
		return nil
	}
	p := *at
	return &p
}

type timingDriver struct {
	*sim.Driver
	moves  []image.Point
	wheels []timedWheelCall
}

func (d *timingDriver) MouseMoveRel(_ context.Context, dx, dy int) error {
	d.moves = append(d.moves, image.Pt(dx, dy))
	return nil
}
func (d *timingDriver) Wheel(_ context.Context, at *image.Point, notches int) error {
	d.wheels = append(d.wheels, timedWheelCall{at: copyPoint(at), notches: notches})
	return nil
}

type batchTimingDriver struct {
	*timingDriver
	motion   [][3]int
	sequence []timedWheelCall
	err      error
}

func (d *batchTimingDriver) TimedMouseMove(_ context.Context, dx, dy, ms int) error {
	d.motion = append(d.motion, [3]int{dx, dy, ms})
	return d.err
}
func (d *batchTimingDriver) TimedWheel(_ context.Context, at *image.Point, notches, interval int) error {
	d.sequence = append(d.sequence, timedWheelCall{copyPoint(at), notches, interval})
	return d.err
}

func TestTimedInputsDelegateOneBoundedPrimitive(t *testing.T) {
	d := &batchTimingDriver{timingDriver: &timingDriver{Driver: sim.New(nil, 4)}}
	r := Runner{Driver: d, Humanizer: NewHumanizer(3), ReferenceSize: image.Pt(200, 100), FrameSize: image.Pt(100, 50)}
	for _, step := range []recipe.Step{
		{Action: "mouse_move_rel", DX: 91, DY: -37, DurationMS: 180, Timing: "exact"},
		{Action: "wheel", X: 100, Y: 60, DY: -3, IntervalMS: 40, Timing: "exact"},
		{Action: "wheel", DY: 2, IntervalMS: 50, Timing: "exact"},
	} {
		if err := r.Step(context.Background(), step); err != nil {
			t.Fatal(err)
		}
	}
	if len(d.motion) != 1 || d.motion[0] != ([3]int{91, -37, 180}) || len(d.moves) != 0 {
		t.Fatalf("movement subdivided or rescaled: timed=%v raw=%v", d.motion, d.moves)
	}
	if len(d.sequence) != 2 || len(d.wheels) != 0 || *d.sequence[0].at != (image.Pt(50, 30)) || d.sequence[0].notches != -3 || d.sequence[0].interval != 40 || d.sequence[1].at != nil || d.sequence[1].interval != 50 {
		t.Fatalf("wheel position/timing changed: timed=%+v raw=%v", d.sequence, d.wheels)
	}
	// A delegated failure must not replay the same input via the fallback.
	d.err = errors.New("remote input failed")
	if err := r.Step(context.Background(), recipe.Step{Action: "mouse_move_rel", DX: 30, DurationMS: 100}); !errors.Is(err, d.err) || len(d.moves) != 0 {
		t.Fatalf("replayed failed remote input: %v raw=%v", err, d.moves)
	}
}

func TestInputsWithoutTimedCapabilityKeepLocalSubdivision(t *testing.T) {
	d := &timingDriver{Driver: sim.New(nil, 4)}
	r := Runner{Driver: d, Humanizer: NewHumanizer(3)}
	if err := r.Step(context.Background(), recipe.Step{Action: "mouse_move_rel", DX: 91, DY: -37, DurationMS: 180, Timing: "exact"}); err != nil {
		t.Fatal(err)
	}
	var sum image.Point
	for _, move := range d.moves {
		sum = sum.Add(move)
	}
	if len(d.moves) != 12 || sum != (image.Pt(91, -37)) {
		t.Fatalf("local curve changed: %v sum=%v", d.moves, sum)
	}
	if err := r.Step(context.Background(), recipe.Step{Action: "wheel", DY: -3, IntervalMS: 40, Timing: "exact"}); err != nil {
		t.Fatal(err)
	}
	if len(d.wheels) != 3 {
		t.Fatalf("notches not split: %+v", d.wheels)
	}
	for _, call := range d.wheels {
		if call.at != nil || call.notches != -1 {
			t.Fatalf("local wheel changed: %+v", call)
		}
	}
}

func TestTimedInputLimitKeepsLongerActionsLocal(t *testing.T) {
	for _, tc := range []struct {
		name    string
		step    recipe.Step
		batched bool
	}{
		{"movement at limit", recipe.Step{Action: "mouse_move_rel", DX: 91, DY: -37, DurationMS: 1000, Timing: "exact"}, true},
		{"movement over limit", recipe.Step{Action: "mouse_move_rel", DX: 91, DY: -37, DurationMS: 1001, Timing: "exact"}, false},
		{"wheel at limit", recipe.Step{Action: "wheel", DY: 3, IntervalMS: 500, Timing: "exact"}, true},
		{"wheel over limit", recipe.Step{Action: "wheel", DY: 3, IntervalMS: 501, Timing: "exact"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &batchTimingDriver{timingDriver: &timingDriver{Driver: sim.New(nil, 4)}}
			// Realtime is false: boundary checks exercise dispatch without waiting
			// or sending any device input.
			r := Runner{Driver: d, Humanizer: NewHumanizer(3)}
			if err := r.Step(context.Background(), tc.step); err != nil {
				t.Fatal(err)
			}
			batched := len(d.motion) + len(d.sequence)
			local := len(d.moves) + len(d.wheels)
			if tc.batched && (batched != 1 || local != 0) || !tc.batched && (batched != 0 || local < 2) {
				t.Fatalf("wrong dispatch at timing boundary: batched=%d local=%d", batched, local)
			}
		})
	}
}
