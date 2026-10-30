package webui

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/deps"
)

// fakeDep is a required dependency whose installation fails with fail,
// or waits for release and then makes it present.
type fakeDep struct {
	mu      sync.Mutex
	present bool
	fail    error
	release chan struct{}
	calls   int
}

func (d *fakeDep) Check(context.Context) deps.Status {
	d.mu.Lock()
	defer d.mu.Unlock()
	return deps.Status{Name: "maa", Title: "MaaFramework runtime", Required: true, OK: d.present, Detail: "not installed"}
}

func (d *fakeDep) Install(ctx context.Context, progress func(deps.Progress)) error {
	d.mu.Lock()
	d.calls++
	fail, release := d.fail, d.release
	d.mu.Unlock()
	if fail != nil {
		return fail
	}
	progress(deps.Progress{Stage: "download", Message: "MAA.zip", Done: 5, Total: 10})
	if release != nil {
		<-release
	}
	d.mu.Lock()
	d.present = true
	d.mu.Unlock()
	return nil
}

type depsReply struct {
	deps.State
	Managed bool `json:"managed"`
	Seq     int  `json:"seq"`
}

func waitInstall(t *testing.T, s *Server) {
	t.Helper()
	if done := s.deps.Running(); done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("the installation did not end")
		}
	}
}

// The gate's API: missing (a failed start-up install, as offline) →
// runs and cooks refused → 安装依赖 (a second click joins it) → present,
// the stream reports it, and runs pass the gate.
func TestDependencyGate(t *testing.T) {
	c := newConsole(t)
	var st depsReply
	if c.do("GET", "/api/deps", nil, &st); st.Managed || !st.Ready {
		t.Fatalf("a console without a manager is gated: %+v", st)
	}
	dep := &fakeDep{fail: errors.New("dial tcp: no route to host")}
	c.s.UseDeps(deps.NewManager(dep))
	waitInstall(t, c.s)
	if code := c.do("GET", "/api/deps", nil, &st); code != 200 || !st.Managed || st.Ready || st.Installing || !strings.Contains(st.Error, "no route to host") || len(st.Deps) != 1 || st.Deps[0].OK {
		t.Fatalf("after a failed start: %d %+v", code, st)
	}
	var e map[string]any
	if code := c.do("POST", "/api/runs", map[string]any{"recipe": "zzz_daily", "game": "C:/Game.exe"}, &e); code != http.StatusServiceUnavailable || !strings.Contains(e["error"].(string), "dependencies missing: MaaFramework runtime (not installed); install them with \"aliceloop runtime install\"") {
		t.Fatalf("run while missing: %d %v", code, e)
	}
	if code := c.do("POST", "/api/cooks", map[string]any{}, &e); code != http.StatusServiceUnavailable {
		t.Fatalf("cook while missing: %d %v", code, e)
	}

	release := make(chan struct{})
	dep.mu.Lock()
	dep.fail, dep.release = nil, release
	dep.mu.Unlock()
	if code := c.do("POST", "/api/deps/install", nil, &st); code != 200 {
		t.Fatalf("install: %d %+v", code, st)
	}
	after := st.Seq
	deadline := time.Now().Add(5 * time.Second)
	for !c.s.deps.State().Installing && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if code := c.do("POST", "/api/deps/install", nil, &st); code != 200 || !st.Installing {
		t.Fatalf("second click: %d %+v", code, st)
	}
	if code := c.do("POST", "/api/runs", map[string]any{"recipe": "zzz_daily", "game": "C:/Game.exe"}, &e); code != http.StatusServiceUnavailable || !strings.Contains(e["error"].(string), "being installed") {
		t.Fatalf("run while installing: %d %v", code, e)
	}

	// The stream reports the progress and then the lifted gate.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", c.http.URL+"/api/deps/events?after="+itoa(after), nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	close(release)
	sawProgress := false
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		line, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		var ev deps.State
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Progress != nil && ev.Progress.Total == 10 {
			sawProgress = true
		}
		if ev.Ready && !ev.Installing {
			break
		}
	}
	if !sawProgress {
		t.Fatal("the stream carried no progress")
	}
	waitInstall(t, c.s)
	var done depsReply
	if c.do("GET", "/api/deps", nil, &done); !done.Ready || done.Installing || done.Error != "" || done.Progress != nil {
		t.Fatalf("after the install: %+v", done)
	}
	if dep.calls != 2 {
		t.Fatalf("installs = %d, want 2 (the failed start and one for both clicks)", dep.calls)
	}
	if code := c.do("POST", "/api/runs", map[string]any{"recipe": "zzz_daily"}, &e); code == http.StatusServiceUnavailable {
		t.Fatalf("run still gated: %v", e)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
