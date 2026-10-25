package console_test

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/console"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func connectKeyBatch(t *testing.T, fake *fakeConsole) *console.Driver {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(server.Close)
	d := &console.Driver{URL: server.URL, Target: recipe.Target{Driver: "sim"}}
	if err := d.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestKeyBatchOneFiniteRecipeWithoutFrameEvidence(t *testing.T) {
	fake := &fakeConsole{}
	d := connectKeyBatch(t, fake)
	if err := d.TimedKeyTapBatch(context.Background(), "E", []int{300, 300}); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.runs) != 1 || fake.frameRequests != 0 {
		t.Fatalf("batch split or claimed cached action frame: runs=%d frameGET=%d", len(fake.runs), fake.frameRequests)
	}
	run := fake.runs[0]
	if run.Target != d.Target || len(run.Perception.ROIs) != 0 || run.Escalation == nil || !run.Escalation.StopOnly || len(run.Choices) != 1 {
		t.Fatalf("unsafe remote recipe: %+v", run)
	}
	pulse := recipe.Step{Action: "key_hold", Key: "E", DurationMS: 40, Timing: "exact"}
	wait := recipe.Step{Action: "wait", DurationMS: 300, Timing: "exact"}
	if !reflect.DeepEqual(run.Choices[0].Steps, []recipe.Step{pulse, wait, pulse, wait, pulse}) {
		t.Fatalf("changed finite batch: %+v", run.Choices[0].Steps)
	}
}

func TestKeyBatchInvalidBeforeRemoteRun(t *testing.T) {
	fake := &fakeConsole{}
	d := connectKeyBatch(t, fake)
	for _, intervals := range [][]int{nil, {-1}, {921}, {math.MaxInt}, make([]int, 25)} {
		if err := d.TimedKeyTapBatch(context.Background(), "E", intervals); err == nil {
			t.Fatalf("accepted %v", intervals)
		}
	}
	if err := d.TimedKeyTapBatch(context.Background(), "", []int{300}); err == nil {
		t.Fatal("accepted empty key")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.runs) != 0 {
		t.Fatal("invalid batch reached console")
	}
}

func TestKeyBatchDeadlineStopsAndJoins(t *testing.T) {
	fake := &fakeConsole{block: true}
	d := connectKeyBatch(t, fake)
	start := time.Now()
	err := d.TimedKeyTapBatch(context.Background(), "E", []int{300, 300})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2500*time.Millisecond {
		t.Fatalf("missing input deadline: elapsed=%v err=%v", time.Since(start), err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.running || fake.stops != 1 || len(fake.runs) != 1 {
		t.Fatalf("deadline replayed or failed to join: running=%v stops=%d runs=%d", fake.running, fake.stops, len(fake.runs))
	}
}

func TestKeyBatchParentCancellationStopsAndJoins(t *testing.T) {
	started := make(chan struct{})
	fake := &fakeConsole{block: true, started: started}
	d := connectKeyBatch(t, fake)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.TimedKeyTapBatch(ctx, "E", []int{300, 300}) }()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.running || fake.stops != 1 || len(fake.runs) != 1 {
		t.Fatal("cancellation failed to stop/join without replay")
	}
}

func TestKeyBatchReleaseFailureAndIdentityRemainMandatory(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fake     *fakeConsole
		contains string
	}{
		{"release", &fakeConsole{releaseFailure: "cannot release input"}, "cannot release input"},
		{"old terminal", &fakeConsole{earlyTerminal: true, releaseFailure: "late release failure"}, "late release failure"},
		{"wrong tick", &fakeConsole{wrongTick: true}, "deadline"},
		{"wrong finish", &fakeConsole{wrongFinished: true}, "deadline"},
		{"lost start", &fakeConsole{block: true, dropStart: true}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := connectKeyBatch(t, tc.fake)
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			err := d.TimedKeyTapBatch(ctx, "E", []int{300})
			if err == nil || !strings.Contains(err.Error(), tc.contains) {
				t.Fatalf("unverified success/error lost: %v", err)
			}
			tc.fake.mu.Lock()
			defer tc.fake.mu.Unlock()
			if tc.fake.running || len(tc.fake.runs) != 1 {
				t.Fatal("failed input replayed or still active")
			}
		})
	}
}

func TestKeyBatchFinishedStopsInputTimerButStillWaitsForCleanup(t *testing.T) {
	gate := make(chan struct{})
	fake := &fakeConsole{terminalGate: gate}
	d := connectKeyBatch(t, fake)
	done := make(chan error, 1)
	go func() { done <- d.TimedKeyTapBatch(context.Background(), "E", []int{300}) }()
	select {
	case err := <-done:
		t.Fatalf("returned before terminal: %v", err)
	case <-time.After(1100 * time.Millisecond):
	}
	close(gate)
	if err := <-done; err != nil {
		t.Fatalf("input timer incorrectly covered post-finish cleanup: %v", err)
	}
}
