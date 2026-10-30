package desktop

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/internal/webui"
	"github.com/portwatcher/aliceloop/pkg/config"
)

// fakeShell stands in for MyGo: Show runs see while the "window" is open,
// then closes it, or waits for ctx when see is nil.
type fakeShell struct {
	unavailable error
	showErr     error
	see         func(w Window)
	shown       []Window
}

func (f *fakeShell) Available() error { return f.unavailable }

func (f *fakeShell) Show(ctx context.Context, w Window) error {
	f.shown = append(f.shown, w)
	if f.showErr != nil {
		return f.showErr
	}
	if f.see != nil {
		f.see(w)
		return nil
	}
	<-ctx.Done()
	return nil
}

// console is the real webui server on a scratch home, counting Close.
type console struct {
	*webui.Server
	mu     sync.Mutex
	closed int
}

func newConsole(t *testing.T) *console {
	s := webui.New(context.Background(), config.Config{})
	s.Home = t.TempDir()
	s.Examples = t.TempDir()
	return &console{Server: s}
}

func (c *console) Close() {
	c.Server.Close()
	c.mu.Lock()
	c.closed++
	c.mu.Unlock()
}

func (c *console) closes() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// noBrowser records the URLs Run or Serve would open in the browser.
func noBrowser(t *testing.T) *[]string {
	var opened []string
	old, oldPort := browse, fallbackPort
	browse = func(u string) {
		browsedMu.Lock()
		opened = append(opened, u)
		browsedMu.Unlock()
	}
	fallbackPort = 0
	t.Cleanup(func() { browse, fallbackPort = old, oldPort })
	return &opened
}

// get fetches path from the console the way the window's page does: a
// same-origin request to the loopback URL.
func get(t *testing.T, base, path string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, base+path, nil)
	req.Header.Set("Origin", base)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestRunShowsTheConsoleAndClosingTheWindowStopsIt(t *testing.T) {
	opened := noBrowser(t)
	c := newConsole(t)
	var url string
	shell := &fakeShell{see: func(w Window) {
		url = w.URL
		if !strings.HasPrefix(w.URL, "http://127.0.0.1:") {
			t.Errorf("window URL %q is not loopback", w.URL)
		}
		if code, body := get(t, w.URL, "/"); code != http.StatusOK || !strings.Contains(body, "AliceLoop") {
			t.Errorf("console page: %d %.80q", code, body)
		}
		if code, _ := get(t, w.URL, "/api/recipes"); code != http.StatusOK {
			t.Errorf("console API: %d", code)
		}
		if c.closes() != 0 {
			t.Error("console closed while the window is open")
		}
	}}
	var out bytes.Buffer
	if err := Run(context.Background(), c, shell, &out); err != nil {
		t.Fatal(err)
	}
	if len(shell.shown) != 1 || shell.shown[0].Title != "AliceLoop" || shell.shown[0].Width == 0 {
		t.Fatalf("windows shown: %+v", shell.shown)
	}
	if c.closes() != 1 {
		t.Fatalf("console closed %d times after the window closed", c.closes())
	}
	if _, err := http.Get(url + "/"); err == nil {
		t.Fatal("the server still answers after the window closed")
	}
	if len(*opened) != 0 || out.Len() != 0 {
		t.Fatalf("a window run opened the browser %v or printed %q", *opened, out.String())
	}
}

func TestRunQuitsTheWindowWhenContextEnds(t *testing.T) {
	noBrowser(t)
	c := newConsole(t)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if err := Run(ctx, c, &fakeShell{}, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if c.closes() != 1 {
		t.Fatalf("console closed %d times", c.closes())
	}
}

func TestRunWithoutAWindowServesInTheBrowser(t *testing.T) {
	opened := noBrowser(t)
	c := newConsole(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shell := &fakeShell{unavailable: errors.New("no display")}
	var out syncBuffer
	done := make(chan error, 1)
	go func() { done <- Run(ctx, c, shell, &out) }()
	url := waitFor(t, opened)
	if code, _ := get(t, url, "/"); code != http.StatusOK {
		t.Fatalf("fallback console: %d", code)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(shell.shown) != 0 {
		t.Fatal("Show called on a shell without windows")
	}
	if s := out.String(); !strings.Contains(s, "no display") || !strings.Contains(s, "AliceLoop console: "+url) {
		t.Fatalf("output %q", s)
	}
}

func TestRunFallsBackToTheBrowserWhenTheWindowFails(t *testing.T) {
	opened := noBrowser(t)
	c := newConsole(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shell := &fakeShell{showErr: errors.New("webview failed")}
	var out syncBuffer
	done := make(chan error, 1)
	go func() { done <- Run(ctx, c, shell, &out) }()
	url := waitFor(t, opened)
	if url != shell.shown[0].URL {
		t.Fatalf("browser opened %q, window was %q", url, shell.shown[0].URL)
	}
	if code, _ := get(t, url, "/"); code != http.StatusOK {
		t.Fatalf("console after the window failed: %d", code)
	}
	cancel()
	<-done
	if !strings.Contains(out.String(), "webview failed") {
		t.Fatalf("output %q", out.String())
	}
}

func TestServeRejectsABadPort(t *testing.T) {
	c := newConsole(t)
	if err := Serve(context.Background(), c, 0, false, io.Discard); err == nil {
		t.Fatal("port 0 accepted")
	}
	if c.closes() != 1 {
		t.Fatal("console left open")
	}
}

func waitFor(t *testing.T, opened *[]string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if u := browsed(opened); u != "" {
			return u
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the browser was never opened")
	return ""
}

var browsedMu sync.Mutex

func browsed(opened *[]string) string {
	browsedMu.Lock()
	defer browsedMu.Unlock()
	if len(*opened) == 0 {
		return ""
	}
	return (*opened)[0]
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// The window hands the console the paths of dropped files and its native
// open dialog, which the Cook page reaches over /api/desktop; once the
// window closes the console has no picker.
func TestRunBridgesDropsAndThePicker(t *testing.T) {
	noBrowser(t)
	c := newConsole(t)
	shell := &fakeShell{see: func(w Window) {
		if w.FilesDropped == nil || w.Ready == nil {
			t.Fatal("the window got no bridge")
		}
		w.Ready(func(folder bool) ([]string, error) { return []string{`C:\Games\Game.exe`}, nil })
		w.FilesDropped([]string{`D:\routes\a.json`})
		if code, body := get(t, w.URL, "/api/desktop"); code != http.StatusOK || !strings.Contains(body, `"window":true`) || !strings.Contains(body, `"drop_seq":1`) {
			t.Errorf("bridge: %d %s", code, body)
		}
		if code, body := get(t, w.URL, "/api/desktop/drop?after=0"); code != http.StatusOK || !strings.Contains(body, "a.json") {
			t.Errorf("drop: %d %s", code, body)
		}
	}}
	if err := Run(context.Background(), c, shell, io.Discard); err != nil {
		t.Fatal(err)
	}
}
