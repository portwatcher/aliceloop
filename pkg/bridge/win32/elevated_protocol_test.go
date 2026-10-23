package win32

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
)

type heldController struct {
	*sim.Driver
	started, released chan struct{}
}

func (d *heldController) KeyHold(ctx context.Context, key string, ms int) error {
	close(d.started)
	defer close(d.released)
	<-ctx.Done()
	return ctx.Err()
}

func TestElevatedControllerStreamsCaptureAndReleasesInputOnStop(t *testing.T) {
	parent, child := net.Pipe()
	driver := &heldController{Driver: sim.New(nil, 4), started: make(chan struct{}), released: make(chan struct{})}
	if err := driver.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- serveController(context.Background(), child, driver, func() error { return nil }) }()
	var reaped atomic.Int32
	remote := &elevatedController{connection: parent, reap: func() { reaped.Add(1) }}
	defer remote.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := remote.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	img, data, err := remote.Screencap(ctx)
	if err != nil || img == nil || img.Bounds() == (image.Rectangle{}) || !bytes.HasPrefix(data, []byte{137, 80, 78, 71}) {
		t.Fatalf("capture=%v, error=%v", img, err)
	}
	held, stop := context.WithCancel(ctx)
	result := make(chan error, 1)
	go func() { result <- remote.KeyHold(held, "W", 300000) }()
	select {
	case <-driver.started:
	case <-ctx.Done():
		t.Fatal("key hold did not start")
	}
	stop()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("stop result=%v", err)
		}
	case <-ctx.Done():
		t.Fatal("Stop did not interrupt the controller")
	}
	select {
	case <-driver.released:
	case <-ctx.Done():
		t.Fatal("worker did not release held input")
	}
	remote.Close()
	remote.Close()
	if reaped.Load() != 1 {
		t.Fatal("worker must be reaped exactly once")
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("worker did not exit")
	}
}

func TestElevatedControllerRejectsReplacedTargetAndUnboundedPackets(t *testing.T) {
	parent, child := net.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- serveController(context.Background(), child, sim.New(nil, 4), func() error { return errors.New("target window changed") })
	}()
	remote := &elevatedController{connection: parent}
	defer remote.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := remote.Connect(ctx); err == nil {
		t.Fatal("replaced target was accepted")
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("missing target identity error")
		}
	case <-ctx.Done():
		t.Fatal("worker did not stop")
	}
	var packet bytes.Buffer
	binary.Write(&packet, binary.LittleEndian, uint32(65537))
	var request controllerRequest
	if err := readPacket(&packet, &request, 65536); err == nil {
		t.Fatal("unbounded request accepted")
	}
	if result := controllerOperation(ctx, sim.New(nil, 4), controllerRequest{Operation: "execute", Key: "arbitrary command"}); result.Error == "" {
		t.Fatal("unknown privileged operation accepted")
	}
}
