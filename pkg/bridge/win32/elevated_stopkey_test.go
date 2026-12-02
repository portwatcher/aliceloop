package win32

import (
	"context"
	"image"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
)

// stopKeyController is a helper's driver whose stop key the test presses.
type stopKeyController struct {
	*heldController
	stop chan struct{}
}

func (d *stopKeyController) stopKeySignal() <-chan struct{} { return d.stop }

func TestTheStopKeyEndsAHoldAndRefusesInputAfterIt(t *testing.T) {
	parent, child := net.Pipe()
	driver := &stopKeyController{&heldController{Driver: sim.New(nil, 4), started: make(chan struct{}), released: make(chan struct{})}, make(chan struct{})}
	if err := driver.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- serveController(context.Background(), child, driver, func() error { return nil }) }()
	var stops atomic.Int32
	remote := &elevatedController{connection: parent, onStop: func() { stops.Add(1) }}
	defer remote.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := remote.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	held := make(chan error, 1)
	go func() { held <- remote.KeyHold(ctx, "W", 5000) }()
	<-driver.started
	close(driver.stop)
	select {
	case <-driver.released:
	case <-ctx.Done():
		t.Fatal("the stop key did not end the hold")
	}
	if err := <-held; err == nil {
		t.Fatal("the stopped hold reported success")
	}
	if err := remote.KeyTap(ctx, "F"); err == nil || !strings.Contains(err.Error(), "stopped by the stop key") {
		t.Fatalf("input after the stop: %v", err)
	}
	if _, _, err := remote.Screencap(ctx); err != nil {
		t.Fatalf("capture after the stop: %v", err)
	}
	if stops.Load() != 1 {
		t.Fatalf("onStop called %d times", stops.Load())
	}
}

// stopDuringCapture is a helper's driver whose capture ignores its context
// and succeeds, as PrintWindow does, while the test presses the stop key.
type stopDuringCapture struct {
	*cancelController
	stop           chan struct{}
	capIn, capGo   chan struct{}
	downIn, downGo chan struct{}
	block, panics  bool
}

// KeyDown waits, when downGo is set, for the test after it pressed.
func (d *stopDuringCapture) KeyDown(ctx context.Context, k string) error {
	err := d.cancelController.KeyDown(ctx, k)
	if d.downGo != nil {
		close(d.downIn)
		<-d.downGo
	}
	return err
}

func (d *stopDuringCapture) stopKeySignal() <-chan struct{} { return d.stop }
func (d *stopDuringCapture) Screencap(ctx context.Context) (image.Image, []byte, error) {
	if d.panics {
		panic("capture exploded")
	}
	if d.block {
		close(d.capIn)
		<-d.capGo
	}
	return d.cancelController.Driver.Screencap(context.Background())
}

func stopSession(t *testing.T) (*stopDuringCapture, *elevatedController, *atomic.Int32) {
	t.Helper()
	d := &stopDuringCapture{cancelController: newCancelController(), stop: make(chan struct{}), capIn: make(chan struct{}), capGo: make(chan struct{})}
	if err := d.Driver.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	parent, child := net.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- serveControllerSession(context.Background(), child, d, func() error { return nil }, 150*time.Millisecond)
	}()
	stops := &atomic.Int32{}
	r := &elevatedController{connection: parent, cleanupTimeout: 250 * time.Millisecond, onStop: func() { stops.Add(1) }}
	t.Cleanup(func() {
		r.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("session did not exit")
		}
	})
	if err := r.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return d, r, stops
}

// A stop during an operation that ignores its context (a capture) releases
// the keys held by key_down as soon as the operation returns, though it
// succeeded; the capture's frame still arrives, flagged as stopped.
func TestTheStopKeyDuringACaptureReleasesHeldKeys(t *testing.T) {
	d, r, stops := stopSession(t)
	ctx := context.Background()
	if err := r.KeyDown(ctx, "W"); err != nil {
		t.Fatal(err)
	}
	d.block = true
	capErr := make(chan error, 1)
	go func() { _, _, err := r.Screencap(ctx); capErr <- err }()
	<-d.capIn
	close(d.stop)
	time.Sleep(30 * time.Millisecond)
	if d.heldCount() != 1 {
		t.Fatal("released before the capture returned, racing it")
	}
	close(d.capGo)
	if err := <-capErr; err != nil {
		t.Fatalf("the capture itself failed: %v", err)
	}
	if d.heldCount() != 0 {
		t.Fatal("W is still held after the stop key")
	}
	if stops.Load() != 1 {
		t.Fatalf("onStop called %d times", stops.Load())
	}
}

// A stop while nothing runs releases at once.
func TestTheStopKeyWhileIdleReleasesAtOnce(t *testing.T) {
	d, r, stops := stopSession(t)
	if err := r.KeyDown(context.Background(), "W"); err != nil {
		t.Fatal(err)
	}
	close(d.stop)
	deadline := time.Now().Add(time.Second)
	for d.heldCount() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if d.heldCount() != 0 {
		t.Fatal("the idle stop did not release W")
	}
	if err := r.KeyDown(context.Background(), "A"); err == nil || !strings.Contains(err.Error(), "stopped") {
		t.Fatalf("input after the stop: %v", err)
	}
	if stops.Load() != 1 || d.heldCount() != 0 {
		t.Fatalf("stops %d, held %d", stops.Load(), d.heldCount())
	}
}

// A key_down that was on its way when the stop came is released and
// reported as stopped, not as a key the parent may think is down.
func TestTheStopKeyDuringAKeyDownReleasesIt(t *testing.T) {
	d, r, stops := stopSession(t)
	d.downIn, d.downGo = make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	go func() { result <- r.KeyDown(context.Background(), "W") }()
	<-d.downIn
	close(d.stop)
	time.Sleep(20 * time.Millisecond)
	close(d.downGo)
	if err := <-result; err == nil || !strings.Contains(err.Error(), "stopped") {
		t.Fatalf("a key_down crossed by the stop: %v", err)
	}
	if d.heldCount() != 0 || stops.Load() != 1 {
		t.Fatalf("held %d, stops %d", d.heldCount(), stops.Load())
	}
}

// A panicking operation answers with an error and the session releases
// what was held, instead of ending the helper with keys down.
func TestAPanickingOperationReleasesAndKeepsTheSession(t *testing.T) {
	d, r, _ := stopSession(t)
	if err := r.KeyDown(context.Background(), "W"); err != nil {
		t.Fatal(err)
	}
	d.panics = true
	if _, _, err := r.Screencap(context.Background()); err == nil || !strings.Contains(err.Error(), "panicked") {
		t.Fatalf("panic: %v", err)
	}
	if d.heldCount() != 0 {
		t.Fatal("W held after a panic")
	}
	d.panics = false
	if _, _, err := r.Screencap(context.Background()); err != nil {
		t.Fatalf("session after the panic: %v", err)
	}
}
