package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/resolver"
	"github.com/portwatcher/aliceloop/pkg/runrecipe"
)

// fakeRun writes evidence the way runrecipe does: a run directory with
// probe events and a judged frame, one entry pass with its own events and
// run.json, and a blocker notice. With hold it waits for hold or Stop.
type fakeRun struct {
	root  string
	hold  chan struct{}
	saw   chan RunRequest
	lines int
}

func (f *fakeRun) run(ctx context.Context, req RunRequest, h RunHooks) (runrecipe.Record, error) {
	if f.saw != nil {
		f.saw <- req
	}
	h.Log("prepared %s", filepath.Base(req.Dir))
	seq, err := evidence.Open(f.root, "zzz_daily", evidence.NewRunID(time.Now()))
	if err != nil {
		return runrecipe.Record{}, err
	}
	h.Opened(seq.Dir)
	img := image.NewRGBA(image.Rect(0, 0, 64, 36))
	img.Set(1, 1, color.White)
	frame, _ := seq.SaveFrame("probe-start", img)
	seq.Record(evidence.Event{Kind: "probe", OK: true, Detail: map[string]any{"screen": "Main"}, Frame: frame})
	entry, err := evidence.Open(seq.Dir, "entries", "01-Start-1")
	if err != nil {
		return runrecipe.Record{}, err
	}
	for i := 0; i < f.lines; i++ {
		entry.Record(evidence.Event{Kind: "AliceScreen", Node: fmt.Sprintf("N%03d", i), OK: true, Detail: map[string]any{"classification": map[string]any{"screen": "Menu"}}})
	}
	h.Notify.Notify(ctx, resolver.Notice{Blocker: resolver.Blocker{Kind: "popup", Node: "Start", Reason: "a notice covers the menu"}, Message: "paused"})
	if f.hold != nil {
		select {
		case <-f.hold:
		case <-ctx.Done():
			entry.Close()
			seq.Close()
			return runrecipe.Record{}, ctx.Err()
		}
	}
	h.Notify.Notify(ctx, resolver.Notice{Blocker: resolver.Blocker{Kind: "popup", Node: "Start"}, Message: "resumed", Resumed: true})
	entry.WriteJSON("run.json", map[string]any{"success": true})
	entry.Close()
	rec := runrecipe.Record{Recipe: "zzz_daily", PlanReport: maaext.PlanReport{Passed: true,
		Start:   &maaext.StartOutcome{Want: []string{"Main"}, Screen: "Main", Accepted: true},
		Entries: []maaext.StepOutcome{{Index: 0, Name: "Start", Pass: 1, Outcome: maaext.OutcomePassed}, {Index: 1, Name: "Mail", Pass: 1, Outcome: maaext.OutcomeSkipped}}}}
	seq.WriteJSON("run.json", rec)
	return rec, seq.Close()
}

func installZZZ(c *console) {
	c.t.Helper()
	if code := c.do("POST", "/api/recipes/import", packed(c.t, filepath.Join("..", "..", "examples", "zzz_daily")), nil); code != 200 {
		c.t.Fatalf("install: %d", code)
	}
}

func TestRunStreamsEventsInOrder(t *testing.T) {
	c := newConsole(t)
	installZZZ(c)
	f := &fakeRun{root: filepath.Join(c.home, "runs"), lines: 300, saw: make(chan RunRequest, 1)}
	c.s.RunFunc = f.run
	exe := writeExe(t, "ZenlessZoneZero.exe")
	var e map[string]any
	if code := c.do("POST", "/api/runs", map[string]any{"recipe": "zzz_daily"}, &e); code != 400 || !strings.Contains(e["error"].(string), "give the game's path once") {
		t.Fatalf("no game path: %d %v", code, e)
	}
	if code := c.do("POST", "/api/runs", map[string]any{"recipe": "zzz_daily", "entries": []string{"NoSuchNode"}, "game": exe}, &e); code != 400 {
		t.Fatalf("unknown entry: %d %v", code, e)
	}
	var st runStatus
	if code := c.do("POST", "/api/runs", map[string]any{"recipe": "zzz_daily", "game": exe, "stop_on_blocker": false}, &st); code != 200 || st.State != statePreparing {
		t.Fatalf("start: %d %+v", code, st)
	}
	if req := <-f.saw; req.Game != exe || req.StopOnBlocker || len(req.Entries) != 0 {
		t.Fatalf("run request %+v", req)
	}
	events := c.stream("/api/runs/"+st.ID+"/events", 10*time.Second)
	var kinds []string
	next, frames, notices := 0, 0, 0
	var last runStatus
	for i, ev := range events {
		if fmt.Sprint(i+1) != ev.ID && ev.Type != "end" {
			t.Fatalf("event %d has id %s", i+1, ev.ID)
		}
		kinds = append(kinds, ev.Type)
		switch ev.Type {
		case "event":
			var re runEvent
			json.Unmarshal(ev.Data, &re)
			if re.Source == "entries/01-Start-1" {
				if re.Node != fmt.Sprintf("N%03d", next) || re.Screen != "Menu" {
					t.Fatalf("event %d out of order: %+v", next, re)
				}
				next++
			} else if re.Frame != 1 || re.Screen != "Main" {
				t.Fatalf("probe event %+v", re)
			}
		case "frame":
			frames++
		case "notice":
			notices++
		case "status":
			json.Unmarshal(ev.Data, &last)
		}
	}
	if next != f.lines || frames != 1 || notices != 2 || kinds[0] != "status" || kinds[len(kinds)-1] != "end" {
		t.Fatalf("%d entry events, %d frames, %d notices: %v", next, frames, notices, kinds[:min(12, len(kinds))])
	}
	if last.State != statePassed || last.Ended == nil || last.Entries[0].State != "passed" || last.Entries[1].State != "skipped" ||
		last.Blocker == nil || last.Blocker.Waiting || last.Report == nil || last.Report.Start.Screen != "Main" {
		t.Fatalf("final status %s", mustJSON(last))
	}
	var png []byte
	if code := c.do("GET", "/api/runs/"+st.ID+"/frames/1.png", nil, &png); code != 200 || !strings.HasPrefix(string(png), "\x89PNG") {
		t.Fatalf("frame: %d", code)
	}
	for _, p := range []string{"/frames/2.png", "/frames/x.png", "/frames/1.jpg"} {
		if code := c.do("GET", "/api/runs/"+st.ID+p, nil, &e); code != 404 && code != 400 {
			t.Fatalf("%s: %d", p, code)
		}
	}
	// A late client replays from any event.
	if again := c.stream(fmt.Sprintf("/api/runs/%s/events?after=%d", st.ID, len(events)-3), 5*time.Second); len(again) != 3 {
		t.Fatalf("replay: %d events", len(again))
	}
	var list recipeList
	c.do("GET", "/api/recipes", nil, &list)
	if list.Recipes[0].LastRun == nil || !list.Recipes[0].LastRun.Passed {
		t.Fatalf("library last run %+v", list.Recipes[0].LastRun)
	}
}

func TestOneRunAtATimeAndStop(t *testing.T) {
	c := newConsole(t)
	installZZZ(c)
	f := &fakeRun{root: filepath.Join(c.home, "runs"), hold: make(chan struct{})}
	c.s.RunFunc = f.run
	exe := writeExe(t, "ZenlessZoneZero.exe")
	var first runStatus
	if code := c.do("POST", "/api/runs", map[string]any{"recipe": "zzz_daily", "game": exe}, &first); code != 200 {
		t.Fatalf("start: %d", code)
	}
	var e map[string]any
	if code := c.do("POST", "/api/runs", map[string]any{"recipe": "zzz_daily"}, &e); code != 409 || e["running"] != first.ID {
		t.Fatalf("second run: %d %v", code, e)
	}
	if code := c.do("DELETE", "/api/recipes/zzz_daily", nil, &e); code != 409 {
		t.Fatalf("removed the running recipe: %d", code)
	}
	waitFor(t, func() bool {
		var st runStatus
		c.do("GET", "/api/runs/"+first.ID, nil, &st)
		return st.Blocker != nil && st.Blocker.Waiting && st.State == stateRunning
	})
	var st runStatus
	if code := c.do("POST", "/api/runs/"+first.ID+"/stop", nil, &st); code != 200 {
		t.Fatalf("stop: %d", code)
	}
	c.stream("/api/runs/"+first.ID+"/events", 5*time.Second)
	c.do("GET", "/api/runs/"+first.ID, nil, &st)
	if st.State != stateStopped || st.Ended == nil || st.Blocker.Waiting {
		t.Fatalf("stopped run %s", mustJSON(st))
	}
	close(f.hold)
	var second runStatus
	if code := c.do("POST", "/api/runs", map[string]any{"recipe": "zzz_daily", "entries": []string{"Video"}}, &second); code != 200 || second.ID == first.ID {
		t.Fatalf("a run after the stop: %d", code)
	}
	if len(second.Entries) != 1 || second.Entries[0].Name != "Video" {
		t.Fatalf("development entries %+v", second.Entries)
	}
	c.stream("/api/runs/"+second.ID+"/events", 5*time.Second)
	var runs struct {
		Runs   []runStatus `json:"runs"`
		Active string      `json:"active"`
	}
	if c.do("GET", "/api/runs", nil, &runs); len(runs.Runs) != 2 || runs.Active != "" {
		t.Fatalf("runs %+v", runs)
	}
	if code := c.do("GET", "/api/runs/nope", nil, &e); code != 404 {
		t.Fatalf("unknown run: %d", code)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// The console's run checks what the CLI's checks, before it remembers the
// game's path or starts anything, and refuses with the CLI's message.
func TestRunPreflightTouchesNothing(t *testing.T) {
	c := newConsole(t)
	c.s.Preflight = c.s.realPreflight
	c.s.Config = config.Config{RuntimeDir: filepath.Join(t.TempDir(), "runtime"), ADBPath: "adb"}
	started := false
	c.s.RunFunc = func(context.Context, RunRequest, RunHooks) (runrecipe.Record, error) {
		started = true
		return runrecipe.Record{}, nil
	}
	installZZZ(c)
	exe := writeExe(t, "ZenlessZoneZero.exe")
	var e map[string]any
	code := c.do("POST", "/api/runs", map[string]any{"recipe": "zzz_daily", "game": exe}, &e)
	l, err := runrecipe.Load(filepath.Join("..", "..", "examples", "zzz_daily"))
	if err != nil {
		t.Fatal(err)
	}
	cli := runrecipe.Preflight(context.Background(), runrecipe.Options{Game: exe}, l, c.s.Config)
	if code != http.StatusBadRequest || cli == nil || e["error"] != cli.Error() || !strings.Contains(cli.Error(), "aliceloop runtime install") {
		t.Fatalf("console %d %v, CLI %v", code, e["error"], cli)
	}
	if path, _ := c.s.games().Remembered(l.Game.ID); path != "" || started {
		t.Fatalf("remembered %q, started %v", path, started)
	}
}
