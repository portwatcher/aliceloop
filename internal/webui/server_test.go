package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/portwatcher/aliceloop/pkg/config"
)

func TestConsoleLoadsRunsStreamsAndStops(t *testing.T) {
	s := New(context.Background(), config.Config{TimeoutSeconds: 1})
	defer s.Close()
	httpServer := httptest.NewServer(s.Handler())
	defer httpServer.Close()
	post := func(path, body string, want int) {
		t.Helper()
		r, e := http.Post(httpServer.URL+path, "text/plain", strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		if r.StatusCode != want {
			t.Fatalf("%s status %d: %s", path, r.StatusCode, b)
		}
	}
	post("/api/run", "{}", 400)
	resp, e := http.Get(httpServer.URL + "/api/example")
	if e != nil {
		t.Fatal(e)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	post("/api/recipe", string(body), 200)
	ws, _, e := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(httpServer.URL, "http")+"/ws", nil)
	if e != nil {
		t.Fatal(e)
	}
	defer ws.Close()
	post("/api/run", `{"max_ticks":40}`, 202)
	post("/api/run", `{}`, 409)
	ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, b, e := ws.ReadMessage()
		if e != nil {
			t.Fatal(e)
		}
		var event map[string]any
		if e = json.Unmarshal(b, &event); e != nil {
			t.Fatal(e)
		}
		if event["kind"] == "tick" {
			if event["state"] == nil || event["scores"] == nil {
				t.Fatal("missing telemetry")
			}
			break
		}
	}
	post("/api/stop", "", 200)
	deadline := time.Now().Add(3 * time.Second)
	for {
		resp, e := http.Get(httpServer.URL + "/api/status")
		if e != nil {
			t.Fatal(e)
		}
		var status struct {
			Running bool `json:"running"`
		}
		json.NewDecoder(resp.Body).Decode(&status)
		resp.Body.Close()
		if !status.Running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run failed to stop")
		}
		time.Sleep(10 * time.Millisecond)
	}
	resp, e = http.Get(httpServer.URL + "/frame.png")
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !bytes.HasPrefix(b, []byte{137, 80, 78, 71}) {
		t.Fatal("missing PNG frame")
	}
}
func TestConsoleRejectsCrossOriginAndRebinding(t *testing.T) {
	s := New(context.Background(), config.Config{})
	defer s.Close()
	for _, tc := range []struct{ host, origin string }{{"attacker.example:7788", ""}, {"127.0.0.1:7788", "https://attacker.example"}} {
		r := httptest.NewRequest("POST", "http://127.0.0.1:7788/api/run", strings.NewReader("{}"))
		r.Host = tc.host
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("cross-origin request accepted: %d", w.Code)
		}
	}
}

func TestConsoleReportsTargetConnectionFailure(t *testing.T) {
	s := New(context.Background(), config.Config{TimeoutSeconds: 1})
	defer s.Close()
	httpServer := httptest.NewServer(s.Handler())
	defer httpServer.Close()
	const missingTarget = `version: "1.0"
name: missing_target
target:
  driver: win32
  platform: windows
  window_title: "AliceLoop nonexistent test target 8291b45b"
perception: {rois: {}}
tasks: [observe]
choices:
  - id: observe
    description: Wait
    steps: [{action: wait, duration_ms: 1}]
`
	response, err := http.Post(httpServer.URL+"/api/recipe", "text/plain", strings.NewReader(missingTarget))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatal("recipe was rejected")
	}
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(httpServer.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	response, err = http.Post(httpServer.URL+"/api/run", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		var event struct {
			Kind    string `json:"kind"`
			Message string `json:"message"`
		}
		if err := ws.ReadJSON(&event); err != nil {
			t.Fatal(err)
		}
		if event.Kind == "status" {
			if !strings.HasPrefix(event.Message, "Run stopped: ") {
				t.Fatalf("target failure was hidden: %s", event.Message)
			}
			break
		}
	}
}
