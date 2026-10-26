package win32

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
)

type cancelController struct {
	*sim.Driver
	mu                  sync.Mutex
	held                map[string]bool
	started             chan struct{}
	settle              chan struct{}
	upErr, operationErr error
	closed              chan struct{}
	upWait              chan struct{}
}

func newCancelController() *cancelController {
	return &cancelController{Driver: sim.New(nil, 4), held: map[string]bool{}, started: make(chan struct{}), closed: make(chan struct{})}
}
func (d *cancelController) KeyDown(_ context.Context, k string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.held[k] = true
	return nil
}
func (d *cancelController) KeyUp(_ context.Context, k string) error {
	if d.upWait != nil {
		<-d.upWait
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.upErr != nil {
		return d.upErr
	}
	delete(d.held, k)
	return nil
}
func (d *cancelController) KeyHold(ctx context.Context, k string, ms int) error {
	_ = d.KeyDown(ctx, k)
	close(d.started)
	<-ctx.Done()
	if d.settle != nil {
		<-d.settle
	}
	return errors.Join(ctx.Err(), d.operationErr)
}
func (d *cancelController) Close() error {
	select {
	case <-d.closed:
	default:
		close(d.closed)
	}
	return nil
}
func (d *cancelController) heldCount() int { d.mu.Lock(); defer d.mu.Unlock(); return len(d.held) }

func cancelTestSession(t *testing.T, d *cancelController) (*elevatedController, <-chan error) {
	t.Helper()
	if err := d.Driver.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	parent, child := net.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- serveControllerSession(context.Background(), child, d, func() error { return nil }, 150*time.Millisecond)
	}()
	r := &elevatedController{connection: parent, cleanupTimeout: 250 * time.Millisecond}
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
	return r, done
}

func TestControllerCancelReleasesAndKeepsSession(t *testing.T) {
	d := newCancelController()
	r, _ := cancelTestSession(t, d)
	if err := r.KeyDown(context.Background(), "SHIFT"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.KeyHold(ctx, "W", 60000) }()
	<-d.started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if d.heldCount() != 0 {
		t.Fatal("ACK preceded release of session keys")
	}
	select {
	case <-d.closed:
		t.Fatal("successful cancellation destroyed session")
	default:
	}
	if img, _, err := r.Screencap(context.Background()); err != nil || img == nil {
		t.Fatalf("next capture: %v", err)
	}
}

func TestControllerCancelWaitsForOperationSettlement(t *testing.T) {
	d := newCancelController()
	d.settle = make(chan struct{})
	r, _ := cancelTestSession(t, d)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.KeyHold(ctx, "W", 60000) }()
	<-d.started
	cancel()
	select {
	case err := <-done:
		t.Fatalf("returned before operation release: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(d.settle)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if d.heldCount() != 0 {
		t.Fatal("held input survived ACK")
	}
}

func TestControllerCancelReleaseFailureClosesSession(t *testing.T) {
	for _, mode := range []string{"key up", "operation release"} {
		t.Run(mode, func(t *testing.T) {
			d := newCancelController()
			if mode == "key up" {
				d.upErr = errors.New("release refused")
			} else {
				d.operationErr = errors.New("hold final key up refused")
			}
			r, _ := cancelTestSession(t, d)
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- r.KeyHold(ctx, "W", 60000) }()
			<-d.started
			cancel()
			err := <-done
			if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "refused") {
				t.Fatalf("missing cleanup failure: %v", err)
			}
			if _, _, err := r.Screencap(context.Background()); err == nil {
				t.Fatal("failed cleanup reused session")
			}
		})
	}
}

func TestControllerParentLossCancelsAndReleases(t *testing.T) {
	d := newCancelController()
	r, _ := cancelTestSession(t, d)
	done := make(chan error, 1)
	go func() { done <- r.KeyHold(context.Background(), "W", 60000) }()
	<-d.started
	r.Close()
	if err := <-done; err == nil {
		t.Fatal("lost parent succeeded")
	}
	select {
	case <-d.closed:
	case <-time.After(time.Second):
		t.Fatal("helper did not exit")
	}
	if d.heldCount() != 0 {
		t.Fatal("parent loss left key held")
	}
}

func TestControllerQueuedCancellationDoesNotWaitOrSend(t *testing.T) {
	d := newCancelController()
	r, _ := cancelTestSession(t, d)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.KeyHold(ctx, "W", 60000) }()
	<-d.started
	queued, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.KeyDown(queued, "F"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	stop()
	<-done
	if d.heldCount() != 0 {
		t.Fatal("queued canceled input was sent")
	}
}

func TestControllerReadyHandshakePrecedesAnyInput(t *testing.T) {
	d := newCancelController()
	parent, child := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- serveController(context.Background(), child, d, func() error { return nil }) }()
	r := &elevatedController{connection: parent}
	defer r.Close()
	if err := r.KeyDown(context.Background(), "F"); err == nil {
		t.Fatal("input before ready accepted")
	}
	<-done
	if d.heldCount() != 0 {
		t.Fatal("handshake failure injected input")
	}
}

func TestControllerServerLateCancelReleasesSuccessfulKeyDown(t *testing.T) {
	d := newCancelController()
	r, _ := cancelTestSession(t, d)
	if err := r.KeyDown(context.Background(), "SHIFT"); err != nil {
		t.Fatal(err)
	}
	if d.heldCount() != 1 {
		t.Fatal("test key was not held")
	}
	if err := writePacket(r.connection, controllerRequest{ID: 2, Operation: "cancel"}); err != nil {
		t.Fatal(err)
	}
	var ack controllerResponse
	if err := readPacket(r.connection, &ack, 64<<10); err != nil {
		t.Fatal(err)
	}
	if ack.ID != 2 || ack.Kind != "cancel_ack" || ack.Error != "" || d.heldCount() != 0 {
		t.Fatalf("bad release ACK: %+v", ack)
	}
	if _, _, err := r.Screencap(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestControllerUnsettledReleaseDoesNotRaceClose(t *testing.T) {
	d := newCancelController()
	d.upWait = make(chan struct{})
	parent, child := net.Pipe()
	defer child.Close()
	done := make(chan error, 1)
	go func() {
		done <- serveControllerSession(context.Background(), child, d, func() error { return nil }, 30*time.Millisecond)
	}()
	r := &elevatedController{connection: parent, cleanupTimeout: 20 * time.Millisecond}
	defer r.Close()
	if err := r.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	call := make(chan error, 1)
	go func() { call <- r.KeyHold(ctx, "W", 60000) }()
	<-d.started
	cancel()
	if err := <-call; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, errControllerReleaseUnsettled) {
		t.Fatalf("lost unsettled cleanup: %v", err)
	}
	select {
	case <-d.closed:
		t.Fatal("Close raced blocked KeyUp")
	default:
	}
	close(d.upWait)
}

func TestControllerCancelValidationFailureStillReleases(t *testing.T) {
	d := newCancelController()
	parent, child := net.Pipe()
	var invalid atomic.Bool
	done := make(chan error, 1)
	go func() {
		done <- serveControllerSession(context.Background(), child, d, func() error {
			if invalid.Load() {
				return errors.New("target changed")
			}
			return nil
		}, 100*time.Millisecond)
	}()
	r := &elevatedController{connection: parent}
	defer r.Close()
	if err := r.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := r.KeyDown(context.Background(), "W"); err != nil {
		t.Fatal(err)
	}
	invalid.Store(true)
	if err := writePacket(parent, controllerRequest{ID: 2, Operation: "cancel"}); err != nil {
		t.Fatal(err)
	}
	var ack controllerResponse
	if err := readPacket(parent, &ack, 64<<10); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ack.Error, "target changed") || d.heldCount() != 0 {
		t.Fatalf("validation bypassed release: %+v", ack)
	}
	if err := <-done; err == nil {
		t.Fatal("changed target retained session")
	}
}
