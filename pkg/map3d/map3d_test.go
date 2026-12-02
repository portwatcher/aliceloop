package map3d

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeService(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := r.Method + " " + r.URL.Path
		if t := r.URL.Query().Get("t"); t != "" {
			call += " t=" + t
		}
		calls = append(calls, call)
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/health":
			fmt.Fprint(w, `{"service":"aliceloop-map3d","version":1,"keyframes":533,"device":"cuda"}`)
		case "/config":
			var cfg map[string]any
			if err := json.Unmarshal(body, &cfg); err != nil {
				http.Error(w, `{"error":"bad json"}`, 400)
				return
			}
			if _, ok := cfg["hfov_deg"]; !ok {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":"hfov_deg missing"}`)
				return
			}
			fmt.Fprint(w, `{"config":{}}`)
		case "/locate":
			q := r.URL.Query()
			if q.Get("w") != "3" || q.Get("h") != "2" || len(body) != 3*2*4 || body[0] != 10 || body[3] != 255 {
				w.WriteHeader(400)
				fmt.Fprintf(w, `{"error":"got w=%s h=%s and %d bytes"}`, q.Get("w"), q.Get("h"), len(body))
				return
			}
			fmt.Fprint(w, `{"state":"located","mode":"track","inliers":1811,"frame":7,"focal":1255.9,
				"position":[1,2,3],"forward":[0,0,-1],"up":[0,1,0],"yaw_deg":-3.5,"pitch_deg":-15.2,
				"route_t":1931.4,"route_offset":0.8,"ms":{"total":181.2}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestClientLocatesARawFrame(t *testing.T) {
	srv, calls := fakeService(t)
	c := NewClient(srv.URL + "/")
	ctx := context.Background()
	h, err := c.Health(ctx)
	if err != nil || h.Keyframes != 533 || h.Device != "cuda" {
		t.Fatalf("health %+v %v", h, err)
	}
	if err := c.Configure(ctx, Config{HFOVDeg: 74.8, HUD: [][4]float64{{0, 0, .2, .05}}}); err != nil {
		t.Fatal(err)
	}
	// A paletted image is converted to packed RGBA before it is sent.
	img := image.NewNRGBA(image.Rect(5, 5, 8, 7))
	img.Set(5, 5, color.NRGBA{10, 20, 30, 255})
	for y := 5; y < 7; y++ {
		for x := 5; x < 8; x++ {
			if x != 5 || y != 5 {
				img.Set(x, y, color.NRGBA{1, 1, 1, 255})
			}
		}
	}
	f, err := c.Locate(ctx, img)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Located() || f.Inliers != 1811 || f.Position[2] != 3 || f.YawDeg != -3.5 || f.MS["total"] != 181.2 || f.Focal != 1255.9 {
		t.Fatalf("fix %+v", f)
	}
	if got := strings.Join(*calls, ","); got != "GET /health,POST /config,POST /locate" {
		t.Fatalf("calls %s", got)
	}
	// the route time the frame is expected at goes along when known
	if _, err := c.LocateAt(ctx, img, 1931.25); err != nil {
		t.Fatal(err)
	}
	if got := (*calls)[len(*calls)-1]; got != "POST /locate t=1931.250" {
		t.Fatalf("call %s", got)
	}
}

func TestClientReportsTheServiceError(t *testing.T) {
	srv, _ := fakeService(t)
	c := NewClient(srv.URL)
	err := c.Configure(context.Background(), Config{})
	if err == nil || !strings.Contains(err.Error(), "hfov_deg missing") {
		t.Fatalf("err %v", err)
	}
	if err := c.Configure(context.Background(), Config{HFOVDeg: 70, HUD: [][4]float64{{.9, 0, .2, .1}}}); err == nil {
		t.Fatal("a HUD box past the frame's edge was accepted")
	}
	if (Fix{State: StateLocated}).Located() {
		t.Fatal("a fix without a position counts as located")
	}
	if (Fix{State: StateUncertain, Position: []float64{1, 2, 3}}).Located() {
		t.Fatal("an uncertain fix counts as located")
	}
}

func TestRGBAKeepsAPackedImage(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	if RGBA(img) != img {
		t.Fatal("a packed RGBA image was copied")
	}
	sub := img.SubImage(image.Rect(1, 1, 3, 3))
	if r := RGBA(sub); r == img || r.Rect != image.Rect(0, 0, 2, 2) || len(r.Pix) != 16 {
		t.Fatalf("subimage %v %d", r.Rect, len(r.Pix))
	}
}

// TestHelperProcess plays server.py for Start: noise on stdout, the ready
// line, then /health on a real loopback port.
func TestHelperProcess(t *testing.T) {
	mode := os.Getenv("MAP3D_HELPER")
	if mode == "" {
		return
	}
	defer os.Exit(0)
	fmt.Println("Desc dim set to 1536")
	if mode == "exit" {
		os.Exit(3)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(2)
	}
	fmt.Printf(`{"service":"aliceloop-map3d","version":1,"keyframes":5,"ready":true,"port":%d}`+"\n", ln.Addr().(*net.TCPAddr).Port)
	_ = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"service":"aliceloop-map3d","version":1,"keyframes":5}`)
	}))
}

func helper(mode string, seen *[]string) func(ctx context.Context, name string, args ...string) *exec.Cmd {
	return func(ctx context.Context, name string, args ...string) *exec.Cmd {
		*seen = append([]string{name}, args...)
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperProcess")
		cmd.Env = append(os.Environ(), "MAP3D_HELPER="+mode)
		return cmd
	}
}

func mapDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "loc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "loc", "locdb.npz"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestStartWaitsForTheReadyLine(t *testing.T) {
	var seen []string
	dir := mapDir(t)
	scripts := t.TempDir()
	s, err := Start(context.Background(), Options{Python: "py", MapDir: dir, Dir: scripts, ReadyTimeout: 20 * time.Second,
		command: helper("serve", &seen)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Health.Keyframes != 5 || !strings.HasPrefix(s.URL, "http://127.0.0.1:") {
		t.Fatalf("health %+v url %s", s.Health, s.URL)
	}
	if h, err := s.Client.Health(context.Background()); err != nil || h.Keyframes != 5 {
		t.Fatalf("health over HTTP %+v %v", h, err)
	}
	if len(seen) < 6 || seen[0] != "py" || seen[1] != "-I" || seen[3] != "--map" || seen[4] != dir || seen[5] != "--port" {
		t.Fatalf("command %q", seen)
	}
	if b, err := os.ReadFile(seen[2]); err != nil || string(b) != string(ServerScript()) || filepath.Dir(seen[2]) != scripts {
		t.Fatalf("script %s: %v", seen[2], err)
	}
}

func TestStartRefusesWhatCannotWork(t *testing.T) {
	var seen []string
	ctx := context.Background()
	if _, err := Start(ctx, Options{MapDir: mapDir(t)}); err != ErrNoPython {
		t.Fatalf("no python: %v", err)
	}
	if _, err := Start(ctx, Options{Python: "py", MapDir: t.TempDir()}); err == nil || !strings.Contains(err.Error(), "locdb.npz") {
		t.Fatalf("no locdb: %v", err)
	}
	_, err := Start(ctx, Options{Python: "py", MapDir: mapDir(t), Dir: t.TempDir(), ReadyTimeout: 20 * time.Second,
		command: helper("exit", &seen)})
	if err == nil || !strings.Contains(err.Error(), "exited before it was ready") {
		t.Fatalf("early exit: %v", err)
	}
}

func TestWriteScriptIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	a, err := writeScript(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(a)
	b, err := writeScript(dir)
	if err != nil || a != b {
		t.Fatalf("%s %s %v", a, b, err)
	}
	st2, _ := os.Stat(b)
	if !st.ModTime().Equal(st2.ModTime()) {
		t.Fatal("an unchanged script was rewritten")
	}
}

// A run's legs share one service: the context of the leg that started it
// ends before the next leg asks for it.
func TestStartedServiceOutlivesItsCallersContext(t *testing.T) {
	var seen []string
	ctx, cancel := context.WithCancel(context.Background())
	s, err := Start(ctx, Options{Python: "py", MapDir: mapDir(t), Dir: t.TempDir(), ReadyTimeout: 20 * time.Second,
		command: helper("serve", &seen)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cancel()
	time.Sleep(300 * time.Millisecond)
	if _, err := s.Client.Health(context.Background()); err != nil {
		t.Fatalf("the service ended with its caller's context: %v", err)
	}
	s.Close()
	if _, err := s.Client.Health(context.Background()); err == nil {
		t.Fatal("the service still answers after Close")
	}
}

func TestCheckBuildRefusesAnotherBuild(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) {
		if err := os.WriteFile(filepath.Join(dir, "map.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"route": [], "build": "0123456789ab"}`)
	if err := CheckBuild(dir, ""); err != nil {
		t.Fatalf("no build asked for: %v", err)
	}
	if err := CheckBuild(dir, "0123456789ab"); err != nil {
		t.Fatalf("the same build: %v", err)
	}
	if err := CheckBuild(dir, "ba9876543210"); err == nil || !strings.Contains(err.Error(), "build 0123456789ab") {
		t.Fatalf("another build: %v", err)
	}
	write(`{"route": []}`)
	if err := CheckBuild(dir, "0123456789ab"); err == nil || !strings.Contains(err.Error(), "no build id") {
		t.Fatalf("a map from before build ids: %v", err)
	}
	if !BuildID.MatchString("0123456789ab") || BuildID.MatchString("XYZ") || BuildID.MatchString("abc") {
		t.Fatal("build id pattern")
	}
}
