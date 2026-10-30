package webui

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// A cook derived from an example on the page writes the copy under the
// new name, then shows in the 继续 list beside a legacy build session,
// and its key continues it.
func TestSessionsListAndContinue(t *testing.T) {
	c := newConsole(t)
	server, err := harness.StartScript(questionScript())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	var seen CookRequest
	c.s.CookSetup = func(_ context.Context, req CookRequest) (harness.Options, func(), error) {
		seen = req
		return harness.Options{Root: c.s.cooksRoot(), RecipeDir: req.RecipeDir, TaskBook: req.TaskBook, Attachments: req.Attachments, Library: c.s.library(),
			Resume: req.ResumeDir, Caps: req.Caps, Backend: noBackend{}, Model: harness.Endpoint{BaseURL: server.URL, Model: "gpt-6-astra", API: "responses"},
			OpenGuard: harness.SessionLedger(req.Caps.BudgetUSD), Games: &harness.GameStore{Path: c.s.games().Path}, Launcher: harness.NoLauncher{}}, nil, nil
	}
	var st buildStatus
	if code := c.do("POST", "/api/cooks", map[string]any{"name": "zzz_copy", "task": "change the team", "attachments": []string{"example:zzz_daily"}}, &st); code != 200 {
		t.Fatalf("start: %d %+v", code, st)
	}
	l, err := recipe.Load(filepath.Join(c.home, "drafts", "zzz_copy"))
	if err != nil || l.Name != "zzz_copy" || len(l.Entries) == 0 {
		t.Fatalf("derived copy: %v %+v", err, l)
	}
	c.do("POST", "/api/cooks/"+st.ID+"/stop", nil, nil)
	c.stream("/api/cooks/"+st.ID+"/events", time.Minute)

	legacy := filepath.Join(c.home, "builds", "old_daily", "20251001-120000-abcd")
	os.MkdirAll(legacy, 0o755)
	os.WriteFile(filepath.Join(legacy, "session.json"), []byte(`{"version":"aliceloop.build/1","id":"20251001-120000-abcd","recipe":"old_daily","recipe_dir":"D:\\recipes\\old_daily","task_book":"claim the mail","status":"capped","cap":"budget","updated":"2025-10-01T12:00:00Z","counters":{"spent_usd":1.5}}`), 0o644)
	os.MkdirAll(filepath.Join(c.home, "cooks", "broken", "x"), 0o755)
	os.WriteFile(filepath.Join(c.home, "cooks", "broken", "x", "session.json"), []byte("{"), 0o644)

	var list struct {
		Sessions []sessionView `json:"sessions"`
	}
	if code := c.do("GET", "/api/cooks/sessions", nil, &list); code != 200 || len(list.Sessions) != 2 {
		t.Fatalf("sessions: %d %+v", code, list)
	}
	cook, old := list.Sessions[0], list.Sessions[1]
	if cook.Key != "cooks/zzz_copy/"+st.ID || cook.From != "zzz_daily" || cook.Status != harness.StatusStopped || cook.Task != "change the team" {
		t.Fatalf("cook session %+v", cook)
	}
	if old.Root != "builds" || old.Recipe != "old_daily" || old.SpentUSD != 1.5 || old.Cap != "budget" {
		t.Fatalf("legacy session %+v", old)
	}
	var e map[string]any
	for _, key := range []string{"cooks/../x", "other/zzz_copy/" + st.ID, "cooks/zzz_copy/nope", "cooks/zzz_copy"} {
		if code := c.do("POST", "/api/cooks", map[string]any{"session": key}, &e); code == 200 {
			t.Fatalf("%s accepted", key)
		}
	}
	if code := c.do("POST", "/api/cooks", map[string]any{"session": cook.Key, "dry_run": true}, &e); code != 400 {
		t.Fatalf("a dry run continued: %d", code)
	}
	if code := c.do("POST", "/api/cooks", map[string]any{"session": cook.Key}, &st); code != 200 {
		t.Fatalf("continue: %d %+v", code, st)
	}
	if seen.ResumeDir != filepath.Join(c.home, "cooks", "zzz_copy", cook.ID) || seen.RecipeDir != filepath.Join(c.home, "drafts", "zzz_copy") {
		t.Fatalf("continue request %+v", seen)
	}
	c.do("POST", "/api/cooks/"+st.ID+"/stop", nil, nil)
	c.stream("/api/cooks/"+st.ID+"/events", time.Minute)
}

// The draft endpoint says what a name would do.
func TestDraftState(t *testing.T) {
	c := newConsole(t)
	held := filepath.Join(c.home, "drafts", "held")
	os.MkdirAll(held, 0o755)
	os.WriteFile(filepath.Join(held, "recipe.json"), []byte("{}"), 0o644)
	for _, tc := range []struct{ q, state string }{
		{"name=fresh", harness.DirNew},
		{"name=held", harness.DirContinue},
		{"name=held&derive=1", "refused"},
	} {
		var out map[string]any
		if code := c.do("GET", "/api/cooks/draft?"+tc.q, nil, &out); code != 200 || out["state"] != tc.state {
			t.Fatalf("%s: %d %v", tc.q, code, out)
		}
	}
	if code := c.do("GET", "/api/cooks/draft?name=../x", nil, nil); code != 400 {
		t.Fatalf("bad name: %d", code)
	}
}

// In a browser there is no window; the desktop window's picker and drops
// reach the page through the bridge routes.
func TestDesktopBridge(t *testing.T) {
	c := newConsole(t)
	var d map[string]any
	if c.do("GET", "/api/desktop", nil, &d); d["window"] != false {
		t.Fatalf("browser: %v", d)
	}
	if code := c.do("POST", "/api/desktop/pick", map[string]any{"folder": true}, &d); code != http.StatusConflict {
		t.Fatalf("pick without a window: %d", code)
	}
	var asked []bool
	c.s.SetPicker(func(folder bool) ([]string, error) {
		asked = append(asked, folder)
		if folder {
			return nil, nil
		}
		return []string{`C:\Games\Game.exe`}, nil
	})
	var picked struct {
		Paths []string `json:"paths"`
	}
	if c.do("POST", "/api/desktop/pick", map[string]any{"folder": false}, &picked); len(picked.Paths) != 1 {
		t.Fatalf("picked %+v", picked)
	}
	if c.do("POST", "/api/desktop/pick", map[string]any{"folder": true}, &picked); picked.Paths == nil || len(picked.Paths) != 0 || len(asked) != 2 || !asked[1] {
		t.Fatalf("cancelled folder pick %+v %v", picked, asked)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		c.s.FilesDropped([]string{`D:\routes\a.json`, `D:\routes`})
	}()
	var drop struct {
		Seq   int      `json:"seq"`
		Paths []string `json:"paths"`
	}
	if c.do("GET", "/api/desktop/drop?after=0", nil, &drop); drop.Seq != 1 || len(drop.Paths) != 2 {
		t.Fatalf("drop %+v", drop)
	}
	if c.do("GET", "/api/desktop", nil, &d); d["window"] != true || d["drop_seq"] != float64(1) {
		t.Fatalf("window: %v", d)
	}
}
