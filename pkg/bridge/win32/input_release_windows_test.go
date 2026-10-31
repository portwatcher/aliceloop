//go:build windows

package win32

import (
	"context"
	"errors"
	"image"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativeReleaseFailureRetainsKeyAndCloseReportsError(t *testing.T) {
	d := &Driver{held: map[string]int{"W": 87}, hwnd: 123}
	failure := errors.New("OS rejected key up")
	if err := d.releaseKey("W", func(keyboardInput) error { return failure }); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if len(d.held) != 1 {
		t.Fatal("failed key up erased held key")
	}
	if err := d.closeWithRelease(func(keyboardInput) error { return failure }); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if len(d.held) != 1 {
		t.Fatal("failed close erased retryable key")
	}
	if err := d.closeWithRelease(func(k keyboardInput) error {
		if k.Flags&keyUp == 0 {
			t.Fatal("not a release")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(d.held) != 0 {
		t.Fatal("successful close retained held key")
	}
}

func TestReconnectDoesNotReplaceDevicesWithPendingRelease(t *testing.T) {
	kb, mouse := &recordingDevice{}, &recordingDevice{}
	input := &interceptionInput{keyboard: kb, mouse: mouse}
	if err := input.sendKey(keyboardInput{Scan: 0x11}); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("previous device cannot release")
	kb.fail = failure
	d := &Driver{input: input}
	// Reconnection must fail at the outstanding release, before window
	// lookup or opening another device. Nothing reaches a real OS device.
	if err := d.Connect(context.Background()); !errors.Is(err, failure) {
		t.Fatalf("reconnect: %v", err)
	}
	if kb.closed || mouse.closed {
		t.Fatal("original device handles were discarded")
	}
	kb.fail = nil
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if !kb.closed || !mouse.closed {
		t.Fatal("retry did not close the original devices")
	}
}

func TestFocusedInputCancellationPreventsLateDownOrMove(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	sent := false
	err := focusedInput(ctx, func() error { cancel(); return nil }, func() error { sent = true; return nil })
	if !errors.Is(err, context.Canceled) || sent {
		t.Fatalf("err=%v sent=%t", err, sent)
	}
}

// Use actual Driver fields and Close, while replacing capture and all OS input.
// Under -race this catches destruction concurrent with a blocked native call.
type unsettledNativeController struct {
	*Driver
	started, finish, returned chan struct{}
	closes                    atomic.Int32
}

func (d *unsettledNativeController) Screencap(context.Context) (image.Image, []byte, error) {
	close(d.started)
	defer close(d.returned)
	for {
		select {
		case <-d.finish:
			return nil, nil, errors.New("capture stopped")
		default:
			if d.hwnd == 0 {
				return nil, nil, errors.New("destroyed during capture")
			}
			time.Sleep(time.Millisecond)
		}
	}
}
func (d *unsettledNativeController) Close() error { d.closes.Add(1); return d.Driver.Close() }

func TestControllerUnsettledNativeOperationNeverRacesDriverClose(t *testing.T) {
	parent, child := net.Pipe()
	d := &unsettledNativeController{Driver: &Driver{hwnd: 123}, started: make(chan struct{}), finish: make(chan struct{}), returned: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		done <- serveControllerSession(context.Background(), child, d, func() error { return nil }, 20*time.Millisecond)
	}()
	r := &elevatedController{connection: parent}
	defer r.Close()
	if err := r.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	call := make(chan error, 1)
	go func() { _, _, err := r.Screencap(context.Background()); call <- err }()
	<-d.started
	r.Close()
	if err := <-done; err == nil {
		t.Fatal("unsettled operation was accepted")
	}
	if d.closes.Load() != 0 {
		t.Fatal("Close touched active native driver")
	}
	close(d.finish)
	<-d.returned
	<-call
	// Manual fixture cleanup only after the fake native operation has returned.
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
}
