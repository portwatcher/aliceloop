package win32

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
)

type unavailableInputController struct{ *sim.Driver }

func (*unavailableInputController) controllerReady() error {
	return errors.New("Interception mouse is not available")
}

func TestElevatedStartupReportsDriverFailure(t *testing.T) {
	parent, child := net.Pipe()
	driver := &unavailableInputController{sim.New(nil, 4)}
	done := make(chan error, 1)
	go func() { done <- serveController(context.Background(), child, driver, func() error { return nil }) }()
	remote := &elevatedController{connection: parent}
	defer remote.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := remote.Connect(ctx); err == nil || !strings.Contains(err.Error(), "Interception mouse is not available") {
		t.Fatalf("startup error lost across pipe: %v", err)
	}
	remote.Close()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("helper did not close after failed startup")
	}
}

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
	remote := &elevatedController{connection: parent, reap: func() bool { reaped.Add(1); return false }}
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

// rawController captures raw frames with a known pattern.
type rawController struct {
	*sim.Driver
	raws int
}

func (d *rawController) CaptureRaw(context.Context) (*image.RGBA, error) {
	d.raws++
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7)
	}
	return img, nil
}

// capture_raw carries the frame across the pipe as pixels: same size, same
// bytes, no PNG; the PNG capture still works beside it.
func TestElevatedControllerCarriesRawFrames(t *testing.T) {
	parent, child := net.Pipe()
	driver := &rawController{Driver: sim.New(nil, 4)}
	if err := driver.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- serveController(context.Background(), child, driver, func() error { return nil }) }()
	remote := &elevatedController{connection: parent}
	defer remote.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := remote.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	img, err := remote.CaptureRaw(ctx)
	if err != nil || img.Rect != image.Rect(0, 0, 64, 48) || img.Stride != 64*4 || driver.raws != 1 {
		t.Fatalf("raw capture: %v %+v raws=%d", err, img.Rect, driver.raws)
	}
	for i, b := range img.Pix {
		if b != byte(i*7) {
			t.Fatalf("pixel byte %d is %d", i, b)
		}
	}
	if png, data, err := remote.Screencap(ctx); err != nil || png == nil || !bytes.HasPrefix(data, []byte{137, 80, 78, 71}) {
		t.Fatalf("png capture beside raw: %v", err)
	}
	remote.Close()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("worker did not exit")
	}
}
