package webui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/config"
)

// console is a test console: an isolated home, the repository's examples
// and a server on a loopback port.
type console struct {
	t    *testing.T
	s    *Server
	http *httptest.Server
	home string
}

func newConsole(t *testing.T) *console {
	t.Helper()
	home := filepath.Join(t.TempDir(), ".aliceloop")
	s := New(context.Background(), config.Config{})
	s.Home, s.Examples = home, filepath.Join("..", "..", "examples")
	// No Maa runtime here: runs skip the preflight unless a test restores
	// it (TestRunPreflightTouchesNothing).
	s.Preflight = nil
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(func() {
		s.Close()
		ts.Close()
	})
	return &console{t: t, s: s, http: ts, home: home}
}

// do sends a request and decodes a JSON reply into out (when not nil).
func (c *console) do(method, path string, body any, out any) int {
	c.t.Helper()
	var r io.Reader
	ctype := ""
	switch b := body.(type) {
	case nil:
	case []byte:
		r = bytes.NewReader(b)
	case *multipartBody:
		r, ctype = bytes.NewReader(b.data), b.ctype
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			c.t.Fatal(err)
		}
		r, ctype = bytes.NewReader(raw), "application/json"
	}
	req, err := http.NewRequest(method, c.http.URL+path, r)
	if err != nil {
		c.t.Fatal(err)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if out != nil {
		if p, ok := out.(*[]byte); ok {
			*p = data
		} else if err := json.Unmarshal(data, out); err != nil {
			c.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
	}
	return res.StatusCode
}

// sse is one server-sent event.
type sse struct {
	ID   string
	Type string
	Data json.RawMessage
}

// stream reads a stream to its end event, or fails after timeout.
func (c *console) stream(path string, timeout time.Duration) []sse {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", c.http.URL+path, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		c.t.Fatalf("stream %s: %d %s", path, res.StatusCode, res.Header.Get("Content-Type"))
	}
	var out []sse
	var cur sse
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if cur.Type != "" {
				out = append(out, cur)
				if cur.Type == "end" {
					return out
				}
			}
			cur = sse{}
		case strings.HasPrefix(line, "id: "):
			cur.ID = line[4:]
		case strings.HasPrefix(line, "event: "):
			cur.Type = line[7:]
		case strings.HasPrefix(line, "data: "):
			cur.Data = json.RawMessage(line[6:])
		}
	}
	c.t.Fatalf("stream %s ended without an end event (%v) after %d events", path, sc.Err(), len(out))
	return nil
}

func TestConsoleServesThePages(t *testing.T) {
	c := newConsole(t)
	for path, want := range map[string]string{"/": "运行配方", "/library.html": "导入配方", "/cook.html": "烹制配方", "/settings.html": "模型接口", "/map.html": "路线地图", "/style.css": "prefers-color-scheme"} {
		var body []byte
		if code := c.do("GET", path, nil, &body); code != 200 || !strings.Contains(string(body), want) {
			t.Fatalf("%s: %d", path, code)
		}
	}
	res, err := http.Get(c.http.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") {
		t.Fatalf("content security policy %q", csp)
	}
}

func TestConsoleRejectsCrossOriginAndRebinding(t *testing.T) {
	s := New(context.Background(), config.Config{})
	s.Home = t.TempDir()
	defer s.Close()
	for _, tc := range []struct{ method, path, host, origin, site string }{
		{"GET", "/", "attacker.example:7788", "", ""},
		{"GET", "/api/recipes", "127.0.0.1:7788", "https://attacker.example", ""},
		{"POST", "/api/runs", "127.0.0.1:7788", "http://attacker.example", ""},
		{"POST", "/api/runs", "127.0.0.1:7788", "https://127.0.0.1:7788", ""},
		{"POST", "/api/cooks", "127.0.0.1:7788", "", "cross-site"},
		{"DELETE", "/api/recipes/x", "192.168.1.5:7788", "", ""},
	} {
		r := httptest.NewRequest(tc.method, "http://127.0.0.1:7788"+tc.path, strings.NewReader("{}"))
		r.Host = tc.host
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if tc.site != "" {
			r.Header.Set("Sec-Fetch-Site", tc.site)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("%+v accepted: %d", tc, w.Code)
		}
	}
	r := httptest.NewRequest("GET", "http://localhost:7788/api/recipes", nil)
	r.Header.Set("Origin", "http://localhost:7788")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("same-origin request refused: %d %s", w.Code, w.Body)
	}
}

// Every page and module references only embedded files.
func TestStaticPagesReferenceExistingFiles(t *testing.T) {
	static, _ := fs.Sub(assets, "static")
	ref := regexp.MustCompile(`(?:src|href)="(/[^"?#]*)"|from "(/[^"]+)"`)
	files, err := fs.Glob(static, "*")
	if err != nil {
		t.Fatal(err)
	}
	pages := 0
	for _, name := range files {
		if !strings.HasSuffix(name, ".html") && !strings.HasSuffix(name, ".js") {
			continue
		}
		raw, err := fs.ReadFile(static, name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, ".html") {
			pages++
		}
		for _, m := range ref.FindAllStringSubmatch(string(raw), -1) {
			target := strings.TrimPrefix(m[1]+m[2], "/")
			if target == "" || strings.HasPrefix(target, "api/") {
				continue
			}
			if _, err := fs.Stat(static, target); err != nil {
				t.Errorf("%s references /%s, which does not exist", name, target)
			}
		}
		if lines := bytes.Count(raw, []byte("\n")); lines > 600 {
			t.Errorf("%s has %d lines", name, lines)
		}
	}
	if pages != 5 {
		t.Fatalf("%d pages", pages)
	}
}

// writeExe is a stand-in game executable.
func writeExe(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}
