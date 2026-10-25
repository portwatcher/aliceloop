package console_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCancelledPrimitiveWaitsForTerminalAfterIdle(t *testing.T) {
	for _, lostStart := range []bool{false, true} {
		t.Run(map[bool]string{false: "accepted", true: "lost start response"}[lostStart], func(t *testing.T) {
			gate, started := make(chan struct{}), make(chan struct{})
			fake := &fakeConsole{block: true, started: started, dropStart: lostStart, stopTerminalGate: gate, stopFailure: "release held key denied"}
			d := handshakeDriver(t, fake)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- d.KeyHold(ctx, "E", 1000) }()
			<-started
			if !lostStart {
				cancel()
			}
			// The former 500ms diagnostic grace period would return here even
			// though the server became idle before publishing cleanup's result.
			select {
			case err := <-done:
				close(gate)
				t.Fatalf("idle was mistaken for release ACK: %v", err)
			case <-time.After(650 * time.Millisecond):
			}
			fake.mu.Lock()
			idle, stops := !fake.running, fake.stops
			fake.mu.Unlock()
			if !idle || stops != 1 {
				close(gate)
				t.Fatalf("did not stop and join: idle=%v stops=%d", idle, stops)
			}
			close(gate)
			err := <-done
			if err == nil || !strings.Contains(err.Error(), "release held key denied") || (!lostStart && !errors.Is(err, context.Canceled)) {
				t.Fatalf("lost original/cleanup error: %v", err)
			}
		})
	}
}

func TestCancelledPrimitiveMissingTerminalIsExplicitlyUnconfirmed(t *testing.T) {
	fake := &fakeConsole{block: true, noStopTerminal: true}
	d := handshakeDriver(t, fake)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := d.KeyHold(ctx, "E", 1000)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "controller cleanup unconfirmed") {
		t.Fatalf("missing cleanup terminal silently accepted: %v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.running || fake.stops != 1 {
		t.Fatalf("failed to stop owned input: running=%v stops=%d", fake.running, fake.stops)
	}
}

func TestFailedPrimitiveWaitsForDelayedTerminalCause(t *testing.T) {
	fake := &fakeConsole{failure: "native operation failed; release held input denied", failureDelay: 650 * time.Millisecond}
	d := handshakeDriver(t, fake)
	err := d.KeyTap(context.Background(), "E")
	if err == nil || !strings.Contains(err.Error(), fake.failure) {
		t.Fatalf("lost delayed terminal failure: %v", err)
	}
}
