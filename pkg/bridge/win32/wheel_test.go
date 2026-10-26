package win32

import (
	"context"
	"errors"
	"image"
	"net"
	"reflect"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
)

func TestWheelDirectionMatchesWindowsSign(t *testing.T) {
	// Scrolling down is backward rotation, a negative WHEEL_DELTA.
	if int32(wheelData(1)) != -120 || int32(wheelData(-1)) != 120 {
		t.Fatalf("mouseData down=%d up=%d", int32(wheelData(1)), int32(wheelData(-1)))
	}
	var w wheelNotches
	got := []int{w.add(-120), w.add(120), w.add(-40), w.add(-40), w.add(-40), w.add(360), w.add(60), w.add(-60)}
	if want := []int{1, -1, 0, 0, 1, -3, 0, 0}; !reflect.DeepEqual(got, want) {
		t.Fatalf("notches=%v want %v", got, want)
	}
}

// Fake only the OS boundary: these tests never move the cursor or scroll
// applications running on the test machine.
func TestMouseWheelFocusesPositionsAndSendsOneEventPerNotch(t *testing.T) {
	var log []string
	var data []uint32
	w := mouseWheel{
		focus: func() error { log = append(log, "focus"); return nil },
		move:  func(x, y int) error { log = append(log, "move"); return nil },
		send:  func(d uint32) error { log = append(log, "send"); data = append(data, d); return nil },
	}
	if err := w.turn(context.Background(), &image.Point{X: 10, Y: 20}, -2); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(log, []string{"focus", "move", "send", "send"}) || int32(data[0]) != 120 || data[1] != data[0] {
		t.Fatalf("log=%v data=%v", log, data)
	}
	log = nil
	if err := w.turn(context.Background(), nil, 1); err != nil || !reflect.DeepEqual(log, []string{"focus", "send"}) {
		t.Fatalf("cursor wheel log=%v err=%v", log, err)
	}
	refused := errors.New("focus refused")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, tc := range map[string]struct {
		ctx     context.Context
		notches int
		focus   error
	}{
		"zero":      {context.Background(), 0, nil},
		"unbounded": {context.Background(), maxWheelNotches + 1, nil},
		"focus":     {context.Background(), 1, refused},
		"cancelled": {cancelled, 1, nil},
	} {
		sent := 0
		w := mouseWheel{
			focus: func() error { return tc.focus },
			move:  func(int, int) error { return nil },
			send:  func(uint32) error { sent++; return nil },
		}
		if err := w.turn(tc.ctx, nil, tc.notches); err == nil || sent != 0 {
			t.Fatalf("%s: err=%v sent=%d", name, err, sent)
		}
	}
}

type wheelController struct {
	*sim.Driver
	at      *image.Point
	notches int
}

func (d *wheelController) Wheel(_ context.Context, at *image.Point, notches int) error {
	d.at, d.notches = at, notches
	return nil
}

func TestElevatedControllerForwardsWheelAndMouseButtons(t *testing.T) {
	parent, child := net.Pipe()
	driver := &wheelController{Driver: sim.New(nil, 4)}
	go serveController(context.Background(), child, driver, func() error { return nil })
	remote := &elevatedController{connection: parent}
	defer remote.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := remote.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := remote.Wheel(ctx, &image.Point{X: 640, Y: 360}, -3); err != nil {
		t.Fatal(err)
	}
	if driver.at == nil || *driver.at != image.Pt(640, 360) || driver.notches != -3 {
		t.Fatalf("wheel at=%v notches=%d", driver.at, driver.notches)
	}
	if err := remote.Wheel(ctx, nil, 2); err != nil || driver.at != nil || driver.notches != 2 {
		t.Fatalf("cursor wheel at=%v notches=%d err=%v", driver.at, driver.notches, err)
	}
	if err := remote.KeyDown(ctx, "LMB"); err != nil {
		t.Fatal(err)
	}
	if err := remote.KeyUp(ctx, "LMB"); err != nil {
		t.Fatal(err)
	}
	if result := controllerOperation(ctx, driver, controllerRequest{Operation: "wheel", Notches: maxWheelNotches + 1}); result.Error == "" {
		t.Fatal("unbounded wheel accepted")
	}
	if result := controllerOperation(ctx, sim.New(nil, 4), controllerRequest{Operation: "wheel", Notches: 1}); result.Error != "" {
		t.Fatalf("simulator wheel: %s", result.Error)
	}
}

func TestWheelCancelDuringFocusDoesNotMoveCursor(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	moved, sent := false, false
	w := mouseWheel{focus: func() error { cancel(); return nil }, move: func(int, int) error { moved = true; return nil }, send: func(uint32) error { sent = true; return nil }}
	if err := w.turn(ctx, &image.Point{X: 10, Y: 10}, 1); err == nil || moved || sent {
		t.Fatalf("err=%v moved=%t sent=%t", err, moved, sent)
	}
}
