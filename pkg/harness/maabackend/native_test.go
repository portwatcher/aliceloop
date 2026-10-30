package maabackend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/harness"
)

// stuckBackend's controller factory blocks until release is closed, as a
// native call that never returns would; entered is closed when it starts.
// No Maa runtime is involved.
func stuckBackend() (b *Backend, entered, release chan struct{}) {
	entered, release = make(chan struct{}), make(chan struct{})
	b = &Backend{NewController: func(context.Context, string) (maa.CustomController, *maa.Controller, error) {
		close(entered)
		<-release
		return nil, nil, errors.New("released")
	}}
	return b, entered, release
}

// within fails the test when f has not returned after d.
func within[T any](t *testing.T, d time.Duration, f func() T) T {
	t.Helper()
	ch := make(chan T, 1)
	go func() { ch <- f() }()
	select {
	case v := <-ch:
		return v
	case <-time.After(d):
		t.Fatalf("still blocked after %s", d)
		panic("unreachable")
	}
}

func TestConnectReturnsWhenTheContextEnds(t *testing.T) {
	b, entered, release := stuckBackend()
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-entered; cancel() }()
	err := within(t, 5*time.Second, func() error { _, err := b.Connect(ctx, "sim"); return err })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("connect: %v", err)
	}
	// The abandoned call still holds the backend: later operations are
	// refused, not queued behind it, and Close does not wait for it.
	if _, err := b.Capture(context.Background()); !errors.Is(err, harness.ErrBackendBusy) {
		t.Fatalf("capture while the connect runs: %v", err)
	}
	if err := within(t, 5*time.Second, b.Close); err == nil || !strings.Contains(err.Error(), "still in native code") {
		t.Fatalf("close while the connect runs: %v", err)
	}
}

func TestConnectTimeoutIsReportedAndTheBackendRecovers(t *testing.T) {
	b, entered, release := stuckBackend()
	b.ConnectTimeout = 50 * time.Millisecond
	err := within(t, 5*time.Second, func() error { _, err := b.Connect(context.Background(), "sim"); return err })
	<-entered
	if !errors.Is(err, harness.ErrBackendTimeout) {
		t.Fatalf("connect: %v", err)
	}
	if _, err := b.Connect(context.Background(), "sim"); !errors.Is(err, harness.ErrBackendBusy) {
		t.Fatalf("second connect while the first runs: %v", err)
	}
	close(release)
	// Once the abandoned call returns, the backend is usable again.
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := b.Capture(context.Background())
		if errors.Is(err, harness.ErrNotConnected) {
			break
		}
		if !errors.Is(err, harness.ErrBackendBusy) || time.Now().After(deadline) {
			t.Fatalf("capture after the release: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestStopEndsACookStuckInFindWindow is the console's 停止 during a
// find_window that never returns: the cook ends stopped at once and its
// release does not block.
func TestStopEndsACookStuckInFindWindow(t *testing.T) {
	b, entered, release := stuckBackend()
	defer close(release)
	server, err := harness.StartScript(harness.MenuChainScript())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	tmp := t.TempDir()
	exe := filepath.Join(tmp, "sim.exe")
	if err := os.WriteFile(exe, []byte("MZ"), 0o600); err != nil {
		t.Fatal(err)
	}
	caps := harness.DefaultCaps()
	caps.BudgetUSD = 20
	var log strings.Builder
	cook, err := harness.Open(harness.Options{Root: filepath.Join(tmp, "cooks"), RecipeDir: filepath.Join(tmp, "menu_chain"), TaskBook: DryRunTask,
		Backend: b, Model: harness.Endpoint{BaseURL: server.URL, Model: "gpt-6-astra", API: "responses"}, OpenGuard: harness.SessionLedger(caps.BudgetUSD), Caps: caps,
		Clarifier: clarify.Scripted{Answers: map[string]clarify.Answer{"exe": {Text: exe}}}, Games: &harness.GameStore{Path: filepath.Join(tmp, "games.json")},
		Launcher: harness.NoLauncher{}, Out: &log})
	if err != nil {
		t.Fatal(err)
	}
	defer cook.Close()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-entered; cancel() }()
	status := within(t, 10*time.Second, func() string { s, _ := cook.Run(ctx); return s })
	if status != harness.StatusStopped || cook.S.Reason != "interrupted" {
		t.Fatalf("status %s (%s)\n%s", status, cook.S.Reason, log.String())
	}
	last := cook.S.Rounds[len(cook.S.Rounds)-1].Calls
	if c := last[len(last)-1]; c.Name != "find_window" || !c.Failed || !strings.Contains(c.Summary, "interrupted") {
		t.Fatalf("last call %+v", c)
	}
	within(t, 5*time.Second, b.Close)
}
