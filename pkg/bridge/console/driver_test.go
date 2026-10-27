package console_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/portwatcher/aliceloop/internal/webui"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/console"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type fakeConsole struct {
	mu               sync.Mutex
	loaded           recipe.Recipe
	runs             []recipe.Recipe
	running          bool
	block            bool
	dropStart        bool
	pendingStart     bool
	stops            int
	started          chan struct{}
	latest           map[string]any
	sockets          map[*websocket.Conn]bool
	failure          string
	failureDelay     time.Duration
	releaseFailure   string
	terminalGate     <-chan struct{}
	noTerminal       bool
	noTick           bool
	wrongTick        bool
	wrongFinished    bool
	frame            []byte
	frameRequests    int
	changeOnFrame    bool
	dropDiagnostics  bool
	earlyTerminal    bool
	stopTerminalGate <-chan struct{}
	noStopTerminal   bool
	stopFailure      string
}

func (f *fakeConsole) handler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/ws" {
		connection, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		f.mu.Lock()
		if f.sockets == nil {
			f.sockets = map[*websocket.Conn]bool{}
		}
		f.sockets[connection] = true
		f.mu.Unlock()
		defer func() { f.mu.Lock(); delete(f.sockets, connection); f.mu.Unlock(); connection.Close() }()
		for {
			if _, _, err := connection.ReadMessage(); err != nil {
				return
			}
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case "/api/status":
		json.NewEncoder(w).Encode(map[string]any{"running": f.running, "latest": f.latest})
	case "/api/recipe":
		// Decode a new value: reusing the slices mutates earlier run snapshots
		// and retains fields omitted by the next primitive's JSON body.
		f.loaded = recipe.Recipe{}
		if err := json.NewDecoder(r.Body).Decode(&f.loaded); err != nil {
			http.Error(w, err.Error(), 400)
		}
	case "/api/run":
		var settings struct {
			MaxTicks   int  `json:"max_ticks"`
			NoRecovery bool `json:"no_recovery"`
		}
		json.NewDecoder(r.Body).Decode(&settings)
		if settings.MaxTicks != 2 || !settings.NoRecovery {
			http.Error(w, "unbounded relay run", 400)
			return
		}
		f.runs = append(f.runs, f.loaded)
		if f.earlyTerminal {
			f.publish("status", "run complete=true, ticks=1")
		}
		f.running = f.block
		previous := f.latest
		id := f.loaded.Tasks[0]
		if !f.noTick {
			tickID := id
			if f.wrongTick {
				tickID = "another_run"
			}
			f.publishEvent(map[string]any{"kind": "tick", "message": tickID, "time": time.Now().UTC()})
			img := image.NewRGBA(image.Rect(0, 0, 100, 50))
			img.SetRGBA(0, 0, color.RGBA{R: uint8(len(f.runs)), A: 255})
			var encoded bytes.Buffer
			png.Encode(&encoded, img)
			f.frame = encoded.Bytes()
		}
		f.latest = map[string]any{"kind": "finished", "message": "completed=true ticks=1", "time": time.Now().UTC()}
		if f.block {
			f.latest["kind"] = "tick"
			f.latest["message"] = f.loaded.Tasks[0]
		}
		if f.pendingStart {
			f.latest = previous
		}
		if !f.block {
			finishedID := id
			if f.wrongFinished {
				finishedID = "another_run"
			}
			f.latest["state"] = map[string]string{"last_action": finishedID}
			f.publishEvent(f.latest)
			if f.dropDiagnostics {
				for connection := range f.sockets {
					connection.Close()
				}
			}
		}
		if f.failure != "" {
			f.latest = map[string]any{"kind": "finished", "message": "completed=false ticks=1", "time": time.Now().UTC()}
			go func() {
				time.Sleep(f.failureDelay)
				f.mu.Lock()
				defer f.mu.Unlock()
				f.publish("log", f.failure)
				f.publish("status", "Run stopped: "+f.failure)
			}()
		} else if !f.block && !f.noTerminal {
			finish := func() {
				if f.releaseFailure != "" {
					f.publish("status", "Run stopped: "+f.releaseFailure)
				} else {
					f.publish("status", "run complete=true, ticks=1")
				}
			}
			if f.terminalGate != nil {
				go func() {
					<-f.terminalGate
					f.mu.Lock()
					defer f.mu.Unlock()
					finish()
				}()
			} else {
				finish()
			}
		}
		if f.started != nil {
			close(f.started)
			f.started = nil
		}
		if f.dropStart {
			connection, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				connection.Close()
			}
			return
		}
		w.WriteHeader(202)
	case "/api/stop":
		f.stops++
		f.running = false
		publishStop := func() {
			message := "context canceled"
			if f.stopFailure != "" {
				message += "; " + f.stopFailure
			}
			f.publish("status", "Run stopped: "+message)
		}
		if !f.noStopTerminal {
			if f.stopTerminalGate != nil {
				go func() {
					<-f.stopTerminalGate
					f.mu.Lock()
					defer f.mu.Unlock()
					publishStop()
				}()
			} else {
				publishStop()
			}
		}
	case "/frame.png":
		f.frameRequests++
		w.Write(f.frame)
		if f.changeOnFrame {
			f.latest = map[string]any{"kind": "finished", "message": "completed=true ticks=1", "time": time.Now().UTC(), "state": map[string]string{"last_action": "other_run"}}
		}
	default:
		http.NotFound(w, r)
	}
}

// Caller holds f.mu so event writes remain serialized.
func (f *fakeConsole) publish(kind, message string) {
	f.publishEvent(map[string]any{"kind": kind, "message": message, "time": time.Now().UTC()})
}

func (f *fakeConsole) publishEvent(event map[string]any) {
	for connection := range f.sockets {
		_ = connection.WriteJSON(event)
	}
}

func TestPrimitiveFailureIncludesDelayedWebSocketCause(t *testing.T) {
	fake := &fakeConsole{failure: "cannot focus target window", failureDelay: 40 * time.Millisecond}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	defer server.Close()
	var logs []string
	d := &console.Driver{URL: server.URL, Target: recipe.Target{Driver: "sim"}, OnLog: func(message string) { logs = append(logs, message) }}
	if err := d.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	err := d.KeyTap(context.Background(), "C")
	if err == nil || !strings.Contains(err.Error(), "controller cause: cannot focus target window") {
		t.Fatalf("lost original input failure: %v", err)
	}
	if !strings.Contains(strings.Join(logs, "\n"), "cannot focus target window") {
		t.Fatalf("evidence logs omit cause: %v", logs)
	}
	deadline := time.Now().Add(time.Second)
	for {
		fake.mu.Lock()
		open := len(fake.sockets)
		fake.mu.Unlock()
		if open == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("diagnostic websocket leaked")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestFreshCaptureAndReferenceCoordinatesPreserveTarget(t *testing.T) {
	fake := &fakeConsole{}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	defer server.Close()
	target := recipe.Target{Driver: "auto", Platform: "windows", WindowTitle: "Example", ScreenWidth: 200, ScreenHeight: 100, InputMethod: 1}
	d := &console.Driver{URL: server.URL, Target: target}
	if err := d.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, ok := any(d).(bridge.KeyToggle); ok {
		t.Fatal("relay must not pretend to preserve held keys")
	}
	for want := uint8(1); want <= 2; want++ {
		img, data, err := d.Screencap(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(data) == 0 || color.RGBAModel.Convert(img.At(0, 0)).(color.RGBA).R != want {
			t.Fatal("cached screenshot returned")
		}
	}
	if err := d.Tap(context.Background(), 50, 25); err != nil {
		t.Fatal(err)
	}
	if err := d.KeyHold(context.Background(), "LMB", 1200); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.runs) != 4 {
		t.Fatalf("runs=%d", len(fake.runs))
	}
	for _, run := range fake.runs {
		if run.Target != target {
			t.Fatalf("target changed: %+v", run.Target)
		}
		if len(run.Tasks) != 1 || len(run.Choices) != 1 || len(run.Perception.ROIs) != 0 || !run.Escalation.StopOnly {
			t.Fatalf("not an offline ordered primitive: %+v", run)
		}
	}
	tap := fake.runs[2].Choices[0].Steps[0]
	if tap.X != 100 || tap.Y != 50 || tap.Timing != "exact" {
		t.Fatalf("tap rescaled twice: %+v", tap)
	}
	hold := fake.runs[3].Choices[0].Steps[0]
	if hold.DurationMS != 1200 || hold.Key != "LMB" {
		t.Fatalf("hold changed: %+v", hold)
	}
	if fake.stops != 0 {
		t.Fatal("finished operations should not stop the retained console")
	}
}

func TestCancellationStopsAndJoinsOwnedRun(t *testing.T) {
	started := make(chan struct{})
	fake := &fakeConsole{block: true, started: started}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	defer server.Close()
	d := &console.Driver{URL: server.URL, Target: recipe.Target{Driver: "sim"}}
	if err := d.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.KeyHold(ctx, "W", 3000) }()
	<-started
	cancel()
	if err := <-done; err == nil {
		t.Fatal("cancelled hold reported success")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.running || fake.stops != 1 {
		t.Fatalf("input not released: running=%t stops=%d", fake.running, fake.stops)
	}
}

func TestLostStartResponseStopsOnlyIdentifiedRun(t *testing.T) {
	for _, pending := range []bool{false, true} {
		t.Run(map[bool]string{false: "during input", true: "before first tick"}[pending], func(t *testing.T) {
			fake := &fakeConsole{block: true, dropStart: true, pendingStart: pending}
			server := httptest.NewServer(http.HandlerFunc(fake.handler))
			defer server.Close()
			d := &console.Driver{URL: server.URL, Target: recipe.Target{Driver: "sim"}}
			if err := d.Connect(context.Background()); err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if err := d.KeyHold(context.Background(), "W", 3000); err == nil {
				t.Fatal("lost acceptance response reported success")
			}
			fake.mu.Lock()
			defer fake.mu.Unlock()
			if fake.running || fake.stops != 1 {
				t.Fatalf("ambiguous start left input active: running=%t stops=%d", fake.running, fake.stops)
			}
		})
	}
}

func TestRefusesBusyConsoleWithoutStoppingIt(t *testing.T) {
	fake := &fakeConsole{running: true}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	defer server.Close()
	d := &console.Driver{URL: server.URL, Target: recipe.Target{Driver: "sim"}}
	if err := d.Connect(context.Background()); err == nil {
		t.Fatal("accepted busy console")
	}
	if fake.stops != 0 {
		t.Fatal("stopped someone else's run")
	}
	for _, address := range []string{"https://127.0.0.1:1", "http://example.com", "http://user@127.0.0.1", "http://127.0.0.1/api", "http://127.0.0.1?token=x"} {
		if err := (&console.Driver{URL: address}).Connect(context.Background()); err == nil {
			t.Fatalf("accepted %s", address)
		}
	}
}

func TestPublicConsoleAPIIntegration(t *testing.T) {
	s := webui.New(context.Background(), config.Config{})
	defer s.Close()
	server := httptest.NewServer(s.Handler())
	defer server.Close()
	d := &console.Driver{URL: server.URL, Target: recipe.Target{Driver: "sim"}}
	if err := d.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	img, data, err := d.Screencap(context.Background())
	if err != nil || img == nil || len(data) == 0 {
		t.Fatalf("capture: %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if err := d.KeyHold(context.Background(), "W", 5); err != nil {
		t.Fatal(err)
	}
}

func TestWaitConnectedCapturesOnceAfterConnect(t *testing.T) {
	fake := &fakeConsole{}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	defer server.Close()
	d := &console.Driver{URL: server.URL, Target: recipe.Target{Driver: "auto", Platform: "windows", WindowTitle: "Example", InputMethod: 1}}
	if err := d.WaitConnected(context.Background()); err == nil {
		t.Fatal("waited without a connection")
	}
	if err := d.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.WaitConnected(context.Background()); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.runs) != 1 || fake.runs[0].Choices[0].Steps[0].Action != "wait" || fake.stops != 0 {
		t.Fatalf("runs=%d stops=%d", len(fake.runs), fake.stops)
	}
}
