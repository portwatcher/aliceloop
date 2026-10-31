package webui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/update"
)

// releaseServer is the release API with one release, v0.2.0, whose
// binary is "new binary".
func releaseServer(t *testing.T) *httptest.Server {
	bin := update.BinaryName("0.2.0")
	sum := sha256.Sum256([]byte("new binary"))
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/o/r/releases":
			json.NewEncoder(w).Encode([]map[string]any{{"tag_name": "v0.2.0", "html_url": "https://example.test/v0.2.0", "published_at": "2026-10-31T06:54:00Z",
				"assets": []map[string]any{{"name": bin, "size": 10, "digest": "sha256:" + hex.EncodeToString(sum[:]), "url": srv.URL + "/repos/o/r/releases/assets/1"}}}})
		case "/repos/o/r/releases/assets/1":
			w.Write([]byte("new binary"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// useUpdates gives c's console updates of version from srv, replacing a
// stand-in executable; restarts counts the console's restarts.
func useUpdates(c *console, srv *httptest.Server, version string) (exe string, restarts *atomic.Int32) {
	exe = filepath.Join(c.t.TempDir(), "aliceloop.exe")
	if err := os.WriteFile(exe, []byte("old binary"), 0o755); err != nil {
		c.t.Fatal(err)
	}
	restarts = new(atomic.Int32)
	c.s.UseUpdates(Updates{Version: version, Source: update.Source{Repo: "o/r", API: srv.URL, Client: srv.Client()}, Exe: exe, Restart: func() { restarts.Add(1) }})
	return exe, restarts
}

func (c *console) updateState() updateView {
	var v updateView
	if code := c.do("GET", "/api/update", nil, &v); code != 200 {
		c.t.Fatalf("GET /api/update: %d", code)
	}
	return v
}

func TestUpdateChecksAtStartAndInstalls(t *testing.T) {
	c := newConsole(t)
	exe, restarts := useUpdates(c, releaseServer(t), "0.1.0")
	waitFor(t, func() bool { return c.updateState().Checked != nil })
	v := c.updateState()
	if !v.Managed || !v.Auto || v.Dev || !v.Newer || !v.Available || v.Latest.Version != "0.2.0" || v.Error != "" {
		t.Fatalf("after the start's check: %s", mustJSON(v))
	}
	if code := c.do("POST", "/api/update/install", nil, &v); code != 200 {
		t.Fatalf("install: %d %s", code, mustJSON(v))
	}
	waitFor(t, func() bool { return restarts.Load() == 1 })
	v = c.updateState()
	if v.Installed != "0.2.0" || !v.Restarting || v.Installing {
		t.Fatalf("after the install: %s", mustJSON(v))
	}
	if b, _ := os.ReadFile(exe); string(b) != "new binary" {
		t.Fatalf("exe holds %q", b)
	}
	// Installed: nothing more to check or install.
	var again updateView
	if c.do("POST", "/api/update/install", nil, &again); again.Installed != "0.2.0" || restarts.Load() != 1 {
		t.Fatalf("second install: %s", mustJSON(again))
	}
	// The page learns of the install and the restart in one event: it
	// stops following once nothing is checking or installing.
	c.s.Close()
	first := ""
	for _, e := range c.stream("/api/update/events?after=0", 5*time.Second) {
		var ev updateView
		if e.Type == "update" && json.Unmarshal(e.Data, &ev) == nil && ev.Installed != "" && first == "" {
			first = string(e.Data)
			if !ev.Restarting {
				t.Fatalf("installed without restarting: %s", e.Data)
			}
		}
	}
	if first == "" {
		t.Fatal("no event reported the install")
	}
}

func TestUpdateWaitsForTheRun(t *testing.T) {
	c := newConsole(t)
	installZZZ(c)
	f := &fakeRun{root: filepath.Join(c.home, "runs"), hold: make(chan struct{})}
	c.s.RunFunc = f.run
	_, restarts := useUpdates(c, releaseServer(t), "0.1.0")
	waitFor(t, func() bool { return c.updateState().Available })
	var run runStatus
	if code := c.do("POST", "/api/runs", map[string]any{"recipe": "zzz_daily", "game": writeExe(t, "ZenlessZoneZero.exe")}, &run); code != 200 {
		t.Fatalf("start: %d", code)
	}
	var e map[string]any
	if code := c.do("POST", "/api/update/install", nil, &e); code != 409 {
		t.Fatalf("install during a run: %d %v", code, e)
	}
	close(f.hold)
	c.stream("/api/runs/"+run.ID+"/events", 5*time.Second)
	if code := c.do("POST", "/api/update/install", nil, &e); code != 200 {
		t.Fatalf("install after the run: %d %v", code, e)
	}
	waitFor(t, func() bool { return restarts.Load() == 1 })
}

func TestDevBuildsCheckButNeverInstall(t *testing.T) {
	c := newConsole(t)
	exe, _ := useUpdates(c, releaseServer(t), "0.0.0-dev")
	time.Sleep(100 * time.Millisecond)
	if v := c.updateState(); v.Checked != nil || !v.Auto || !v.Dev {
		t.Fatalf("a dev build checked by itself: %s", mustJSON(v))
	}
	var v updateView
	if code := c.do("POST", "/api/update/check", nil, &v); code != 200 || !v.Newer || v.Available {
		t.Fatalf("check: %d %s", code, mustJSON(v))
	}
	var e map[string]any
	if code := c.do("POST", "/api/update/install", nil, &e); code != 409 {
		t.Fatalf("install: %d %v", code, e)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old binary" {
		t.Fatalf("exe holds %q", b)
	}
}

func TestUpdateCheckOff(t *testing.T) {
	c := newConsole(t)
	if code := c.do("PUT", "/api/settings", map[string]any{"update_check": "off"}, nil); code != 200 {
		t.Fatalf("save: %d", code)
	}
	useUpdates(c, releaseServer(t), "0.1.0")
	time.Sleep(100 * time.Millisecond)
	if v := c.updateState(); v.Checked != nil || v.Auto || v.AutoSource != config.SourceFile {
		t.Fatalf("update_check off: %s", mustJSON(v))
	}
	// 检查更新 still checks.
	var v updateView
	if code := c.do("POST", "/api/update/check", nil, &v); code != 200 || !v.Available {
		t.Fatalf("check: %d %s", code, mustJSON(v))
	}
	if code := c.do("PUT", "/api/settings", map[string]any{"update_check": "sometimes"}, nil); code != 400 {
		t.Fatalf("an invalid value: %d", code)
	}
}

func TestNoUpdatesWithout(t *testing.T) {
	c := newConsole(t)
	if v := c.updateState(); v.Managed {
		t.Fatalf("%s", mustJSON(v))
	}
	for _, p := range []string{"/api/update/check", "/api/update/install", "/api/update/restart"} {
		if code := c.do("POST", p, nil, nil); code != 404 {
			t.Errorf("%s: %d", p, code)
		}
	}
}
