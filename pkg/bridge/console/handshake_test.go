package console_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/console"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func handshakeDriver(t *testing.T, fake *fakeConsole) *console.Driver {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(server.Close)
	d := &console.Driver{URL: server.URL, Target: recipe.Target{Driver: "sim"}}
	if err := d.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestCompletedMarkerWaitsForTerminalReleaseOutcome(t *testing.T) {
	for _, failure := range []string{"", "release held input: access denied"} {
		t.Run(map[bool]string{false: "success", true: "release failure"}[failure != ""], func(t *testing.T) {
			gate := make(chan struct{})
			// A stale success published as an earlier run became idle must not
			// acknowledge this run's later finished marker or hide its release error.
			fake := &fakeConsole{terminalGate: gate, releaseFailure: failure, earlyTerminal: true}
			d := handshakeDriver(t, fake)
			done := make(chan error, 1)
			go func() { done <- d.KeyTap(context.Background(), "C") }()
			select {
			case err := <-done:
				close(gate)
				t.Fatalf("completion accepted before terminal release outcome: %v", err)
			case <-time.After(80 * time.Millisecond):
			}
			close(gate)
			err := <-done
			if failure == "" && err != nil || failure != "" && (err == nil || !strings.Contains(err.Error(), failure)) {
				t.Fatalf("terminal failure=%q returned %v", failure, err)
			}
			fake.mu.Lock()
			defer fake.mu.Unlock()
			if fake.frameRequests != 0 {
				t.Fatal("input-only primitive fetched an unqualified cached image")
			}
		})
	}
}

func TestCaptureNeedsOwnObservedTickAndFinishedIdentity(t *testing.T) {
	for _, mode := range []string{"missing tick", "wrong tick", "wrong finish", "missing terminal", "stream closed"} {
		t.Run(mode, func(t *testing.T) {
			fake := &fakeConsole{noTick: mode == "missing tick", wrongTick: mode == "wrong tick", wrongFinished: mode == "wrong finish", noTerminal: mode == "missing terminal", dropDiagnostics: mode == "stream closed"}
			d := handshakeDriver(t, fake)
			ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
			defer cancel()
			if _, _, err := d.Screencap(ctx); err == nil {
				t.Fatal("unproved capture accepted")
			}
			fake.mu.Lock()
			defer fake.mu.Unlock()
			if fake.frameRequests != 0 {
				t.Fatal("cache read without current-run capture proof")
			}
		})
	}
}

func TestMissingOptionalFinalCaptureUsesOnlyCurrentNoInputTick(t *testing.T) {
	// This old-server fixture emits no PNG in its JSON events and leaves
	// /frame.png at the initial tick capture. That capture is sufficient for
	// Screencap's no-input run, even when the optional final capture failed.
	fake := &fakeConsole{}
	d := handshakeDriver(t, fake)
	for i := 0; i < 2; i++ {
		if _, png, err := d.Screencap(context.Background()); err != nil || len(png) == 0 {
			t.Fatalf("current tick capture: %v", err)
		}
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.frameRequests != 2 {
		t.Fatalf("captures=%d", fake.frameRequests)
	}
}

func TestCaptureRejectsConcurrentCacheReplacement(t *testing.T) {
	fake := &fakeConsole{changeOnFrame: true}
	d := handshakeDriver(t, fake)
	if _, _, err := d.Screencap(context.Background()); err == nil || !strings.Contains(err.Error(), "no longer belongs") {
		t.Fatalf("foreign cache accepted: %v", err)
	}
}
