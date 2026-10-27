package maaext

import (
	"context"
	"errors"
	"image"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// The controller adapter needs no native library; Maa only calls it.
func TestDriverControllerMapsKeysAndWheel(t *testing.T) {
	d := sim.New([]recipe.Waypoint{{ID: "a", X: 1}}, 4)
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

// lifetimeDriver keeps its connect context as the connection's lifetime,
// as the console adapter does.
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
	d := &lifetimeDriver{Driver: sim.New([]recipe.Waypoint{{ID: "a", X: 1}}, 4)}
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
