package win32

import (
	"context"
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
