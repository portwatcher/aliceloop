package webui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/harness/maabackend"
)

// TestStopEndsACookStuckInFindWindow is 停止 while find_window waits in a
// call that never returns (a controller factory standing in for Maa's
// native wait, so no runtime is needed): the cook ends stopped with the
// call interrupted, its release does not block, and the next cook starts.
func TestStopEndsACookStuckInFindWindow(t *testing.T) {
	c := newConsole(t)
	server, err := harness.StartScript(harness.MenuChainScript())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	entered, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	var once sync.Once
	released := make(chan struct{}, 4)
	exe := writeExe(t, "Sim.exe")
	c.s.CookSetup = func(_ context.Context, req CookRequest) (harness.Options, func(), error) {
		backend := &maabackend.Backend{NewController: func(context.Context, string) (maa.CustomController, *maa.Controller, error) {
			once.Do(func() { close(entered) })
			<-release
			return nil, nil, errors.New("released")
		}}
		return harness.Options{Root: c.s.cooksRoot(), RecipeDir: req.RecipeDir, TaskBook: req.TaskBook, Caps: req.Caps, Backend: backend,
				Model: harness.Endpoint{BaseURL: server.URL, Model: "gpt-6-astra", API: "responses"}, OpenGuard: harness.SessionLedger(req.Caps.BudgetUSD),
				Clarifier: clarify.Scripted{Answers: map[string]clarify.Answer{"exe": {Text: exe}}}, Games: &harness.GameStore{Path: c.s.games().Path}, Launcher: harness.NoLauncher{}},
			func() { backend.Close(); released <- struct{}{} }, nil
	}
	var st buildStatus
	start := map[string]any{"name": "stuck", "task": "Teleport to the domain.", "caps": map[string]any{"budget_usd": 20}}
	if code := c.do("POST", "/api/cooks", start, &st); code != 200 {
		t.Fatalf("start: %d %+v", code, st)
	}
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("find_window never started")
	}
	base := "/api/cooks/" + st.ID
	if code := c.do("POST", base+"/stop", nil, &st); code != 200 {
		t.Fatalf("stop: %d", code)
	}
	waitFor(t, func() bool { c.do("GET", base, nil, &st); return st.Ended != nil })
	if st.State != harness.StatusStopped {
		t.Fatalf("final status %+v", st)
	}
	select {
	case <-released:
	case <-time.After(5 * time.Second):
		t.Fatal("the cook's release blocks on the abandoned call")
	}
	s, err := harness.LoadSession(st.SessionDir)
	if err != nil {
		t.Fatal(err)
	}
	last := s.Rounds[len(s.Rounds)-1].Calls
	if call := last[len(last)-1]; call.Name != "find_window" || !call.Failed || !strings.Contains(call.Summary, "interrupted") {
		t.Fatalf("last call %+v", call)
	}
	var next buildStatus
	start["name"] = "next"
	if code := c.do("POST", "/api/cooks", start, &next); code != 200 {
		t.Fatalf("a cook after the stop: %d %+v", code, next)
	}
	c.do("POST", "/api/cooks/"+next.ID+"/stop", nil, &next)
}
