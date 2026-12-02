package sight

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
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

// TestFitKeepsTheFramesShape: a 2:1 frame in a square input is scaled to
// its width, centred, and padded above and below; a point comes back to
// where it was.
func TestFitKeepsTheFramesShape(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 400, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 400; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 200, G: 100, B: 50, A: 255})
		}
	}
	// a 20x10 patch of another colour: 5x2.5 pixels of the input
	for y := 100; y < 110; y++ {
		for x := 200; x < 220; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 0, G: 0, B: 250, A: 255})
		}
	}
	dst := make([]byte, 100*100*3)
	f := Fit(dst, 100, 100, img, image.Rectangle{})
	if f.Scale != 0.25 || f.OffX != 0 || f.OffY != 25 {
		t.Fatalf("fit %+v", f)
	}
	at := func(x, y int) [3]byte { i := (y*100 + x) * 3; return [3]byte{dst[i], dst[i+1], dst[i+2]} }
	if at(50, 10) != [3]byte{pad, pad, pad} || at(50, 90) != [3]byte{pad, pad, pad} {
		t.Fatalf("padding %v %v", at(50, 10), at(50, 90))
	}
	if at(10, 30) != [3]byte{200, 100, 50} {
		t.Fatalf("frame %v", at(10, 30))
	}
	// the patch starts at input (50, 25+25): four frame pixels a side, all its colour
	if at(51, 51) != [3]byte{0, 0, 250} {
		t.Fatalf("patch %v", at(51, 51))
	}
	if x, y := f.Back(50, 50); x != 200 || y != 100 {
		t.Fatalf("back %v %v", x, y)
	}
}

// TestFitAveragesWhatAPixelCovers: one bright pixel in four is a quarter
// as bright after a scale by half, not there or gone as the nearest pixel
// would have it.
func TestFitAveragesWhatAPixelCovers(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y += 2 {
		for x := 0; x < 64; x += 2 {
			img.SetRGBA(x, y, color.RGBA{R: 200, G: 200, B: 200, A: 255})
		}
	}
	dst := make([]byte, 32*32*3)
	Fit(dst, 32, 32, img, image.Rectangle{})
	for i, v := range dst {
		if v != 50 {
			t.Fatalf("byte %d is %d, want 50", i, v)
		}
	}
}

// TestFitTakesAPart: a part of the frame fills the input, and Back adds
// the part's corner.
func TestFitTakesAPart(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 300, 300))
	img.SetRGBA(150, 120, color.RGBA{R: 255, A: 255})
	dst := make([]byte, 100*50*3)
	f := Fit(dst, 100, 50, img, image.Rect(100, 100, 200, 150))
	if f.Scale != 1 || f.OffX != 0 || f.OffY != 0 {
		t.Fatalf("fit %+v", f)
	}
	if i := (20*100 + 50) * 3; dst[i] != 255 {
		t.Fatalf("the part's pixel is %d", dst[i])
	}
	if x, y := f.Back(50, 20); x != 150 || y != 120 {
		t.Fatalf("back %v %v", x, y)
	}
}

func TestDetectMapsBoxesBackToTheFrame(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			fmt.Fprint(w, `{"service":"aliceloop-sight","version":1,"model":"m.onnx","names":["mob_plate","other_plate"],"input":[100,100],"provider":"CPUExecutionProvider"}`)
		case "/detect":
			body, _ := io.ReadAll(r.Body)
			got = fmt.Sprintf("%s %d", r.URL.RawQuery, len(body))
			fmt.Fprint(w, `{"boxes":[[0,0.9,50,50,60,55],[1,0.5,0,25,10,30],[7,0.4,0,25,10,30]],"ms":4.5}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL)
	ctx := context.Background()
	if _, _, err := c.Detect(ctx, image.NewRGBA(image.Rect(0, 0, 4, 4)), image.Rectangle{}, 0); err == nil {
		t.Fatal("a client that never connected detected")
	}
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	boxes, took, err := c.Detect(ctx, image.NewRGBA(image.Rect(0, 0, 400, 200)), image.Rectangle{}, 0.3)
	if err != nil {
		t.Fatal(err)
	}
	if got != "w=100&h=100&conf=0.300 30000" {
		t.Fatalf("request %q", got)
	}
	if len(boxes) != 3 || took != 4500*time.Microsecond {
		t.Fatalf("boxes %+v took %v", boxes, took)
	}
	// input (50,50)-(60,55) with the frame at a quarter, 25 rows down
	want := Box{Class: "mob_plate", Score: 0.9, X: 200, Y: 100, W: 40, H: 20}
	if b := boxes[0]; b.Class != want.Class || math.Abs(b.X-want.X)+math.Abs(b.Y-want.Y)+math.Abs(b.W-want.W)+math.Abs(b.H-want.H) > 1e-9 {
		t.Fatalf("box %+v, want %+v", b, want)
	}
	if x, y := boxes[0].Center(); x != 220 || y != 110 {
		t.Fatalf("center %v %v", x, y)
	}
	if boxes[1].Class != "other_plate" || boxes[2].Class != "7" {
		t.Fatalf("classes %q %q", boxes[1].Class, boxes[2].Class)
	}
}

func TestDetectReportsTheServiceError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			fmt.Fprint(w, `{"input":[8,8],"names":[]}`)
			return
		}
		w.WriteHeader(400)
		fmt.Fprint(w, `{"error":"the model takes 16x16 frames, not 8x8"}`)
	}))
	defer srv.Close()
	c := NewClient(srv.URL)
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, _, err := c.Detect(context.Background(), image.NewRGBA(image.Rect(0, 0, 8, 8)), image.Rectangle{}, 0)
	if err == nil || !strings.Contains(err.Error(), "16x16") {
		t.Fatalf("error %v", err)
	}
}

// TestHelperProcess plays server.py for Start: noise on stdout, the ready
// line, then /health on a real loopback port.
func TestHelperProcess(t *testing.T) {
	mode := os.Getenv("SIGHT_HELPER")
	if mode == "" {
		return
	}
	defer os.Exit(0)
	fmt.Println("onnxruntime: loading")
	if mode == "exit" {
		os.Exit(3)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(2)
	}
	const health = `"service":"aliceloop-sight","version":1,"model":"m.onnx","names":["mob_plate"],"input":[1280,736],"provider":"CPUExecutionProvider"`
	fmt.Printf(`{%s,"ready":true,"port":%d}`+"\n", health, ln.Addr().(*net.TCPAddr).Port)
	_ = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, `{%s}`, health) }))
}

func helper(mode string, seen *[]string) func(ctx context.Context, name string, args ...string) *exec.Cmd {
	return func(ctx context.Context, name string, args ...string) *exec.Cmd {
		*seen = append([]string{name}, args...)
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperProcess")
		cmd.Env = append(os.Environ(), "SIGHT_HELPER="+mode)
		return cmd
	}
}

func modelFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "m.onnx")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStartWaitsForTheReadyLine(t *testing.T) {
	var seen []string
	model, scripts := modelFile(t), t.TempDir()
	s, err := Start(context.Background(), Options{Python: "py", Model: model, Provider: "cpu", Dir: scripts,
		ReadyTimeout: 20 * time.Second, command: helper("serve", &seen)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Health.Input != [2]int{1280, 736} || len(s.Health.Names) != 1 || !strings.HasPrefix(s.URL, "http://127.0.0.1:") {
		t.Fatalf("health %+v url %s", s.Health, s.URL)
	}
	if err := s.Connect(context.Background()); err != nil || s.Health.Model != "m.onnx" {
		t.Fatalf("health over HTTP %+v %v", s.Health, err)
	}
	want := []string{"py", "-I", seen[2], "--model", model, "--port", "0", "--provider", "cpu"}
	if strings.Join(seen, " ") != strings.Join(want, " ") {
		t.Fatalf("command %q", seen)
	}
	if b, err := os.ReadFile(seen[2]); err != nil || string(b) != string(ServerScript()) || filepath.Dir(seen[2]) != scripts {
		t.Fatalf("script %s: %v", seen[2], err)
	}
}

func TestStartRefusesWhatCannotWork(t *testing.T) {
	var seen []string
	ctx := context.Background()
	if _, err := Start(ctx, Options{Model: modelFile(t)}); err != ErrNoPython {
		t.Fatalf("no python: %v", err)
	}
	if _, err := Start(ctx, Options{Python: "py", Model: filepath.Join(t.TempDir(), "none.onnx")}); err == nil || !strings.Contains(err.Error(), "model") {
		t.Fatalf("no model: %v", err)
	}
	_, err := Start(ctx, Options{Python: "py", Model: modelFile(t), Dir: t.TempDir(), ReadyTimeout: 20 * time.Second,
		command: helper("exit", &seen)})
	if err == nil || !strings.Contains(err.Error(), "exited before it was ready") {
		t.Fatalf("early exit: %v", err)
	}
}

// A run's fights share one service: the context of the fight that started
// it ends before the next one asks for it.
func TestStartedServiceOutlivesItsCallersContext(t *testing.T) {
	var seen []string
	ctx, cancel := context.WithCancel(context.Background())
	s, err := Start(ctx, Options{Python: "py", Model: modelFile(t), Dir: t.TempDir(), ReadyTimeout: 20 * time.Second,
		command: helper("serve", &seen)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cancel()
	time.Sleep(300 * time.Millisecond)
	if err := s.Connect(context.Background()); err != nil {
		t.Fatalf("the service ended with its caller's context: %v", err)
	}
	s.Close()
	if err := s.Connect(context.Background()); err == nil {
		t.Fatal("the service still answers after Close")
	}
}

func BenchmarkFit1440pTo1280(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 2560, 1440))
	dst := make([]byte, 1280*736*3)
	for b.Loop() {
		Fit(dst, 1280, 736, img, image.Rectangle{})
	}
}

// TestLiveService runs the real service when an interpreter and a model
// are named: ALICELOOP_SIGHT_TEST_PYTHON and ALICELOOP_SIGHT_TEST_MODEL,
// with ALICELOOP_SIGHT_TEST_IMAGE (a PNG) for a frame to look at.
func TestLiveService(t *testing.T) {
	python, model := os.Getenv("ALICELOOP_SIGHT_TEST_PYTHON"), os.Getenv("ALICELOOP_SIGHT_TEST_MODEL")
	if python == "" || model == "" {
		t.Skip("no ALICELOOP_SIGHT_TEST_PYTHON and ALICELOOP_SIGHT_TEST_MODEL")
	}
	s, err := Start(context.Background(), Options{Python: python, Model: model, Dir: t.TempDir(), Log: os.Stderr})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	t.Logf("service %+v", s.Health)
	var img image.Image = image.NewRGBA(image.Rect(0, 0, 2560, 1440))
	if path := os.Getenv("ALICELOOP_SIGHT_TEST_IMAGE"); path != "" {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if img, err = png.Decode(f); err != nil {
			t.Fatal(err)
		}
	}
	var boxes []Box
	var model1, total time.Duration
	const n = 30
	for range n {
		start := time.Now()
		var took time.Duration
		if boxes, took, err = s.Detect(context.Background(), img, image.Rectangle{}, 0.3); err != nil {
			t.Fatal(err)
		}
		model1 += took
		total += time.Since(start)
	}
	t.Logf("a frame: %v in all, %v in the model; %d boxes", total/n, model1/n, len(boxes))
	for _, b := range boxes {
		t.Logf("  %s %.2f at %.0f,%.0f %.0fx%.0f", b.Class, b.Score, b.X, b.Y, b.W, b.H)
	}
}

// A run's fights share one service a model; the pool starts it on the
// first and ends it on Close.
func TestPoolStartsAServiceAModelOnce(t *testing.T) {
	var seen []string
	root := t.TempDir()
	for _, name := range []string{"plates.onnx", "other.onnx"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	starts := 0
	p := &Pool{Python: "py", Root: root, Log: io.Discard, start: func(ctx context.Context, o Options) (*Service, error) {
		starts++
		o.Dir, o.ReadyTimeout, o.command = t.TempDir(), 20*time.Second, helper("serve", &seen)
		return Start(ctx, o)
	}}
	ctx := context.Background()
	a, err := p.Client(ctx, "plates")
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.Client(ctx, "plates")
	if err != nil || a != b || starts != 1 {
		t.Fatalf("the second fight got another service: %v, %d starts", err, starts)
	}
	if !strings.HasSuffix(filepath.ToSlash(seen[4]), "/plates.onnx") {
		t.Fatalf("model %q", seen)
	}
	if c, err := p.Client(ctx, filepath.Join(root, "other.onnx")); err != nil || c == a || starts != 2 {
		t.Fatalf("another model: %v, %d starts", err, starts)
	}
	p.Close()
	if err := a.Connect(ctx); err == nil {
		t.Fatal("the service still answers after the pool closed")
	}
	if _, err := p.Client(ctx, "plates"); err == nil {
		t.Fatal("a closed pool started a service")
	}
	if _, err := NewPool("").Client(ctx, "plates"); err != ErrNoPython {
		t.Fatalf("no interpreter: %v", err)
	}
	if got := ModelPath("", "plates"); !strings.HasSuffix(filepath.ToSlash(got), ".aliceloop/sight/models/plates.onnx") {
		t.Fatalf("default path %s", got)
	}
}
