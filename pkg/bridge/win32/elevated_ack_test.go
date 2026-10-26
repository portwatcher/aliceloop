package win32

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func fakeControllerRead(c net.Conn) (controllerRequest, error) {
	var r controllerRequest
	err := readPacket(c, &r, 64<<10)
	return r, err
}
func fakeReady(c net.Conn) error {
	r, err := fakeControllerRead(c)
	if err != nil {
		return err
	}
	return writePacket(c, controllerResponse{ID: r.ID, Kind: "response"})
}

func TestControllerLateCancelDrainsACKBeforeNextRequest(t *testing.T) {
	parent, child := net.Pipe()
	defer child.Close()
	r := &elevatedController{connection: parent}
	defer r.Close()
	started, canceled, ackWait, ackRelease := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	serverDone := make(chan error, 1)
	go func() {
		if err := fakeReady(child); err != nil {
			serverDone <- err
			return
		}
		op, err := fakeControllerRead(child)
		if err != nil {
			serverDone <- err
			return
		}
		close(started)
		<-canceled
		// The normal operation can finish before the helper reads cancel.
		if err = writePacket(child, controllerResponse{ID: op.ID, Kind: "response"}); err != nil {
			serverDone <- err
			return
		}
		cancel, err := fakeControllerRead(child)
		if err != nil {
			serverDone <- err
			return
		}
		if cancel.Operation != "cancel" || cancel.ID != op.ID {
			serverDone <- errors.New("wrong cancel")
			return
		}
		close(ackWait)
		<-ackRelease
		if err = writePacket(child, controllerResponse{ID: op.ID, Kind: "cancel_ack"}); err != nil {
			serverDone <- err
			return
		}
		next, err := fakeControllerRead(child)
		if err == nil && next.ID != op.ID+1 {
			err = errors.New("next request ID incorrect")
		}
		if err == nil {
			err = writePacket(child, controllerResponse{ID: next.ID, Kind: "response"})
		}
		serverDone <- err
	}()
	if err := r.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() { first <- r.KeyDown(ctx, "W") }()
	<-started
	cancel()
	close(canceled)
	<-ackWait
	next := make(chan error, 1)
	go func() { next <- r.Connect(context.Background()) }()
	select {
	case err := <-first:
		t.Fatalf("returned without ACK: %v", err)
	case <-time.After(15 * time.Millisecond):
	}
	select {
	case err := <-next:
		t.Fatalf("next call escaped before ACK: %v", err)
	default:
	}
	close(ackRelease)
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := <-next; err != nil {
		t.Fatal(err)
	}
	if err := <-serverDone; err != nil {
		t.Fatal(err)
	}
}

func TestControllerInvalidOrMissingCancelACKClosesPipe(t *testing.T) {
	for _, mode := range []string{"missing", "wrong ID", "normal instead of ACK", "release error", "wrong original ID"} {
		t.Run(mode, func(t *testing.T) {
			parent, child := net.Pipe()
			defer child.Close()
			r := &elevatedController{connection: parent, cleanupTimeout: 40 * time.Millisecond}
			defer r.Close()
			started := make(chan struct{})
			serverDone := make(chan struct{})
			go func() {
				defer close(serverDone)
				if fakeReady(child) != nil {
					return
				}
				op, err := fakeControllerRead(child)
				if err != nil {
					return
				}
				close(started)
				cancel, err := fakeControllerRead(child)
				if err != nil || cancel.Operation != "cancel" {
					return
				}
				response := controllerResponse{ID: op.ID, Kind: "response", Error: context.Canceled.Error()}
				if mode == "wrong original ID" {
					response.ID++
				}
				if writePacket(child, response) != nil {
					return
				}
				ack := controllerResponse{ID: op.ID, Kind: "cancel_ack"}
				switch mode {
				case "wrong ID":
					ack.ID++
				case "normal instead of ACK":
					ack.Kind = "response"
				case "release error":
					ack.Error = "key up failed"
				}
				if mode != "missing" && writePacket(child, ack) != nil {
					return
				}
				_, _ = fakeControllerRead(child) // Failure must close, never send next input.
			}()
			if err := r.Connect(context.Background()); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- r.KeyHold(ctx, "W", 60000) }()
			<-started
			start := time.Now()
			cancel()
			err := <-done
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("lost cancellation: %v", err)
			}
			if time.Since(start) > time.Second {
				t.Fatal("cleanup was not bounded")
			}
			if mode == "release error" && !strings.Contains(err.Error(), "key up failed") {
				t.Fatal(err)
			}
			if err := r.KeyDown(context.Background(), "F"); err == nil {
				t.Fatal("broken ACK allowed reuse")
			}
			select {
			case <-serverDone:
			case <-time.After(time.Second):
				t.Fatal("pipe was not closed")
			}
		})
	}
}

func TestControllerCanceledInitialWriteHasBoundedCleanup(t *testing.T) {
	parent, child := net.Pipe()
	defer child.Close()
	r := &elevatedController{connection: parent, cleanupTimeout: 30 * time.Millisecond}
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := r.Connect(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("initial write blocked cleanup")
	}
}

func TestControllerOldReadyReplyCannotAuthorizeInput(t *testing.T) {
	parent, child := net.Pipe()
	defer child.Close()
	r := &elevatedController{connection: parent}
	defer r.Close()
	go func() { _, _ = fakeControllerRead(child); _ = writePacket(child, controllerResponse{}) }()
	if err := r.Connect(context.Background()); err == nil {
		t.Fatal("old protocol ready accepted")
	}
	if err := r.KeyDown(context.Background(), "F"); err == nil {
		t.Fatal("old protocol allowed input")
	}
}
