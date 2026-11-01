package maaext

import (
	"context"
	"errors"
	"image"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/nav"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
)

// The controller adapter needs no native library; Maa only calls it.
func TestDriverControllerMapsKeysAndWheel(t *testing.T) {
	d := sim.New([]nav.Waypoint{{ID: "a", X: 1}}, 4)
	c := &DriverController{Driver: d, Ctx: context.Background()}
	if !c.Connect() || !c.Connected() {
		t.Fatalf("connect: %v", c.LastError())
	}
	for code, want := range map[int32]string{70: "F", 32: "SPACE", 27: "ESC", 112: "F1", 1: "LMB"} {
		if got, err := c.keyName(code); err != nil || got != want {
			t.Errorf("win32 %d: %q %v", code, got, err)
		}
	}
	android := &DriverController{Driver: d, Android: true}
	if got, _ := android.keyName(34); got != "F" {
		t.Errorf("android F: %q", got)
	}
	if got, _ := android.keyName(187); got != "KEYCODE_187" {
		t.Errorf("android passthrough: %q", got)
	}
	if !c.Scroll(0, -240) || d.Scrolled() != 2 {
		t.Fatalf("Maa dy -240 should be two notches down, got %d (%v)", d.Scrolled(), c.LastError())
	}
	if c.Scroll(0, 50) || c.LastError() == nil {
		t.Fatal("a partial wheel notch was accepted")
	}
	if c.TouchDown(0, 1, 1, 0) {
		t.Fatal("touch contacts are not supported by drivers")
	}
	if img, ok := c.Screencap(); !ok || img.Bounds().Dx() != 640 {
		t.Fatalf("screencap: %v", c.LastError())
	}
}

// closeCountingDriver counts how often the driver's connection ends.
type closeCountingDriver struct {
	bridge.TargetDriver
	closes int
}

func (d *closeCountingDriver) Close() error {
	d.closes++
	return d.TargetDriver.Close()
}

// The driver closes only after Maa's controller is gone: a call in flight
// on a controller that stays in use still needs it.
func TestCloseControllerClosesTheDriverLast(t *testing.T) {
	d := &closeCountingDriver{TargetDriver: sim.New([]nav.Waypoint{{ID: "a", X: 1}}, 4)}
	c := &DriverController{Driver: d, Ctx: context.Background()}
	if !c.Connect() {
		t.Fatalf("connect: %v", c.LastError())
	}
	if err := closeController(func() error { return errors.New("stuck") }, c); err == nil || d.closes != 0 || !c.Connected() {
		t.Fatalf("a controller that failed to destroy closed its driver: err %v, closes %d, connected %v", err, d.closes, c.Connected())
	}
	if err := closeController(func() error { return nil }, nil); err != nil {
		t.Fatalf("no driver to close: %v", err)
	}
	if err := closeController(func() error { return nil }, c); err != nil || d.closes != 1 || c.Connected() {
		t.Fatalf("after Destroy: err %v, closes %d, connected %v", err, d.closes, c.Connected())
	}
}

// lifetimeDriver keeps its connect context as the connection's lifetime,
// as a remote driver would.
type lifetimeDriver struct {
	*sim.Driver
	lifetime context.Context
}

func (d *lifetimeDriver) Connect(ctx context.Context) error {
	d.lifetime = ctx
	return d.Driver.Connect(ctx)
}

func (d *lifetimeDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	if err := d.lifetime.Err(); err != nil {
		return nil, nil, err
	}
	return d.Driver.Screencap(ctx)
}

func TestDriverControllerKeepsTheConnectionLifetime(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	d := &lifetimeDriver{Driver: sim.New([]nav.Waypoint{{ID: "a", X: 1}}, 4)}
	c := &DriverController{Driver: d, Ctx: ctx}
	if !c.Connect() {
		t.Fatalf("connect: %v", c.LastError())
	}
	if _, ok := c.Screencap(); !ok {
		t.Fatalf("the connection ended with Connect: %v", c.LastError())
	}
	cancel()
	if _, ok := c.Screencap(); ok {
		t.Fatal("the connection outlived the run's context")
	}
}

// rawDriver captures raw frames; its PNG capture must stay unused.
type rawDriver struct {
	bridge.TargetDriver
	raws int
}

func (d *rawDriver) CaptureRaw(context.Context) (*image.RGBA, error) {
	d.raws++
	return image.NewRGBA(image.Rect(0, 0, 320, 200)), nil
}
func (d *rawDriver) Screencap(context.Context) (image.Image, []byte, error) {
	return nil, nil, errors.New("the PNG capture must not be used")
}

// A frame served again after an input is older than the input: the capture
// is taken again until the frame changes, within a bound. Nothing else waits.
func TestCaptureAfterAnInputIsNotOlderThanTheInput(t *testing.T) {
	world, err := sim.NewMenuWorld(sim.Perturbations{Latency: &sim.Latency{Frames: 2}}, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &DriverController{Driver: world, Ctx: context.Background()}
	if !c.Connect() {
		t.Fatal(c.LastError())
	}
	captures := func() int { return world.Record().Frames }
	first, ok := c.Screencap()
	if !ok || captures() != 1 {
		t.Fatalf("first capture: ok=%v frames=%d", ok, captures())
	}
	// 角色 opens the character page; the world serves the old frame twice more.
	if !c.Click(62, 92) || world.Record().Page != "character" {
		t.Fatalf("tap: %v on %s", c.LastError(), world.Record().Page)
	}
	page, ok := c.Screencap()
	if !ok || frameKey(page) == frameKey(first) {
		t.Fatalf("the capture after the tap is the frame before it: ok=%v frames=%d", ok, captures())
	}
	if got := world.Record().StaleFrames; got != 2 || captures() != 4 {
		t.Fatalf("stale %d, frames %d: want the two stale frames skipped", got, captures())
	}
	// Without an input a frame is served as it comes, stale or not.
	if _, ok := c.Screencap(); !ok || captures() != 5 {
		t.Fatalf("capture without an input took %d frames", captures()-4)
	}
	// An input that changes nothing gets the same frame after the bound.
	if !c.Click(1, 1) || world.Record().Page != "character" {
		t.Fatalf("dead tap: %v on %s", c.LastError(), world.Record().Page)
	}
	if again, ok := c.Screencap(); !ok || frameKey(again) != frameKey(page) || captures() != 5+1+staleCaptures {
		t.Fatalf("after a dead tap: ok=%v, frames %d, want %d", ok, captures(), 5+1+staleCaptures)
	}
	// The hooks of an observed macro do not count: its watch judges every frame.
	frames := captures()
	if err := c.Move(1, 1); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Screencap(); !ok || captures() != frames+1 {
		t.Fatalf("capture after a hook took %d frames", captures()-frames)
	}
}

func TestDriverControllerCapturesRawWhenTheDriverCan(t *testing.T) {
	d := &rawDriver{TargetDriver: sim.New(nil, 4)}
	c := &DriverController{Driver: d, Ctx: context.Background()}
	if !c.Connect() {
		t.Fatal(c.LastError())
	}
	img, ok := c.Screencap()
	if !ok || img.Bounds().Dx() != 320 || d.raws != 1 {
		t.Fatalf("raw capture: ok=%v raws=%d err=%v", ok, d.raws, c.LastError())
	}
}
