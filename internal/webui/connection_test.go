package webui

import (
	"context"
	"errors"
	"image"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type connectionDriver struct {
	*sim.Driver
	connects, closes int
	held             map[string]bool
	broken           bool
	stopDuringProbe  context.CancelFunc
}

func (d *connectionDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	if d.broken {
		return nil, nil, errors.New("original window disappeared")
	}
	if d.stopDuringProbe != nil {
		// The run is stopped while this capture is in flight.
		d.stopDuringProbe()
		d.stopDuringProbe = nil
		return nil, nil, ctx.Err()
	}
	return d.Driver.Screencap(ctx)
}

func TestStoppedRunKeepsRetainedController(t *testing.T) {
	d := &connectionDriver{Driver: sim.New(nil, 4), held: map[string]bool{}}
	c := &consoleConnection{TargetDriver: d, held: map[string]bool{}}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d.stopDuringProbe = cancel
	if err := c.Connect(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("probe interrupted by the stop returned %v", err)
	}
	if !c.connected || d.closes != 0 {
		t.Fatalf("stop during the probe dropped the helper: connected=%t closes=%d", c.connected, d.closes)
	}
	if err := c.Connect(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("probe of a stopped run returned %v", err)
	}
	if !c.connected || d.closes != 0 {
		t.Fatalf("stop before the probe dropped the helper: connected=%t closes=%d", c.connected, d.closes)
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if d.connects != 1 || d.closes != 0 {
		t.Fatalf("next run did not reuse the helper: connects=%d closes=%d", d.connects, d.closes)
	}
}

func TestChangingTargetDisconnectsRetainedController(t *testing.T) {
	d := &connectionDriver{Driver: sim.New(nil, 4), held: map[string]bool{}}
	s := &Server{KeepConnected: true, recipe: &recipe.Recipe{Target: recipe.Target{Driver: "sim"}}, connection: &consoleConnection{TargetDriver: d, target: recipe.Target{Driver: "auto", Platform: "windows", WindowTitle: "one game"}, connected: true, held: map[string]bool{}}}
	if _, err := s.driverForRun(); err != nil {
		t.Fatal(err)
	}
	if s.connection != nil || d.closes != 1 {
		t.Fatal("previous target connection survived a target change")
	}
}

func TestRetainedControllerDoesNotRebindAfterWindowLoss(t *testing.T) {
	d := &connectionDriver{Driver: sim.New(nil, 4), held: map[string]bool{}}
	c := &consoleConnection{TargetDriver: d, held: map[string]bool{}}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	d.broken = true
	if c.Connect(context.Background()) == nil {
		t.Fatal("lost window reported as connected")
	}
	if c.connected || d.connects != 1 || d.closes != 1 {
		t.Fatalf("silently rebound: connected=%t connects=%d closes=%d", c.connected, d.connects, d.closes)
	}
}

func (d *connectionDriver) Connect(ctx context.Context) error {
	d.connects++
	return d.Driver.Connect(ctx)
}
func (d *connectionDriver) Close() error { d.closes++; return nil }
func (d *connectionDriver) KeyDown(_ context.Context, key string) error {
	d.held[key] = true
	return nil
}
func (d *connectionDriver) KeyUp(_ context.Context, key string) error {
	delete(d.held, key)
	return nil
}

func TestConsoleReusesConnectionAndReleasesInput(t *testing.T) {
	d := &connectionDriver{Driver: sim.New(nil, 4), held: map[string]bool{}}
	c := &consoleConnection{TargetDriver: d, held: map[string]bool{}}
	for range 2 {
		if err := c.Connect(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := c.KeyDown(context.Background(), "w"); err != nil {
			t.Fatal(err)
		}
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		if len(d.held) != 0 {
			t.Fatal("run left held input")
		}
	}
	if d.connects != 1 || d.closes != 0 {
		t.Fatalf("connects=%d closes=%d", d.connects, d.closes)
	}
	if err := c.disconnect(); err != nil {
		t.Fatal(err)
	}
	if d.closes != 1 || c.connected {
		t.Fatal("console exit did not disconnect")
	}
}
