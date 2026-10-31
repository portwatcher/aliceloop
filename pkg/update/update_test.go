package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionOrder(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		newer           bool
	}{
		{"0.2.0", "0.1.0", true},
		{"v0.10.0", "0.9.9", true},
		{"0.1.0", "0.1.0", false},
		{"0.1.0", "0.2.0", false},
		{"0.2.0", "0.2.0-rc.1", true},
		{"0.2.0-rc.2", "0.2.0-rc.1", true},
		{"0.2.0-rc.10", "0.2.0-rc.9", true},
		{"0.2.0-rc.1", "0.2.0-beta", true},
		{"0.2.0-rc.1", "0.2.0-1", true},
		{"0.2.0-rc.1.1", "0.2.0-rc.1", true},
		{"0.1.0", "0.0.0-dev", true},
		{"0.1.0", "", true},
		{"nightly", "0.1.0", false},
		{"0.1", "0.0.1", false},
		{"01.0.0", "0.0.1", false},
		{"0.1.0+build.5", "0.1.0", false},
	} {
		if got := Newer(c.latest, c.current); got != c.newer {
			t.Errorf("Newer(%q, %q) = %t", c.latest, c.current, got)
		}
	}
	for v, dev := range map[string]bool{"0.0.0-dev": true, "0.0.0-dev.ab12cd3": true, "": true, "unknown": true, "0.1.0": false, "0.2.0-rc.1": false} {
		if Dev(v) != dev {
			t.Errorf("Dev(%q) = %t", v, !dev)
		}
	}
}

// fakeGitHub serves releases and their assets the way the release API
// does: the list under /repos/o/r/releases, every asset under its API URL,
// whose body it sends for Accept: application/octet-stream.
type fakeGitHub struct {
	*httptest.Server
	token    string // the token required; "" none
	releases []map[string]any
	files    map[string][]byte // asset id → body
	seen     []string          // requests, as "path auth"
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	g := &fakeGitHub{files: map[string][]byte{}}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		g.seen = append(g.seen, r.URL.Path+" "+auth)
		if g.token != "" && auth != "Bearer "+g.token {
			http.NotFound(w, r) // what GitHub answers for a private repository
			return
		}
		switch {
		case r.URL.Path == "/repos/o/r/releases":
			json.NewEncoder(w).Encode(g.releases)
		case strings.HasPrefix(r.URL.Path, "/repos/o/r/releases/assets/"):
			body, ok := g.files[strings.TrimPrefix(r.URL.Path, "/repos/o/r/releases/assets/")]
			if !ok || r.Header.Get("Accept") != "application/octet-stream" {
				http.NotFound(w, r)
				return
			}
			w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(g.Close)
	return g
}

// release adds a release; files are its assets by name, digest whether
// the API gives each one's sha256.
func (g *fakeGitHub) release(tag string, pre, draft, digest bool, files map[string]string) {
	var assets []map[string]any
	for name, body := range files {
		id := fmt.Sprint(len(g.files) + 1)
		g.files[id] = []byte(body)
		a := map[string]any{"name": name, "size": len(body), "url": g.URL + "/repos/o/r/releases/assets/" + id}
		if digest {
			a["digest"] = "sha256:" + hexSum(body)
		}
		assets = append(assets, a)
	}
	g.releases = append(g.releases, map[string]any{"tag_name": tag, "name": "AliceLoop " + tag, "html_url": "https://example.test/" + tag,
		"body": "notes for " + tag, "draft": draft, "prerelease": pre, "published_at": "2026-10-31T06:54:00Z", "assets": assets})
}

func (g *fakeGitHub) source() Source {
	return Source{Repo: "o/r", API: g.URL, Client: g.Client(), Token: func(context.Context) string { return g.token }}
}

func hexSum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func TestLatestPicksTheNewestPublishedVersion(t *testing.T) {
	g := newFakeGitHub(t)
	g.release("v0.1.0", false, false, true, map[string]string{BinaryName("0.1.0"): "one"})
	g.release("v0.3.0-rc.1", true, false, true, map[string]string{BinaryName("0.3.0-rc.1"): "rc"})
	g.release("v0.2.0", false, false, true, map[string]string{BinaryName("0.2.0"): "two", "SHA256SUMS": "x", "aliceloop-0.2.0-plan9-mips": "other"})
	g.release("v0.9.0", false, true, true, nil)
	g.release("nightly", false, false, true, nil)
	ctx := context.Background()
	r, err := g.source().Latest(ctx, false)
	if err != nil || r.Version != "0.2.0" || r.Tag != "v0.2.0" || r.Binary == nil || r.Binary.Name != BinaryName("0.2.0") || r.Sums == nil || r.Notes != "notes for v0.2.0" {
		t.Fatalf("stable: %+v %v", r, err)
	}
	if r, err = g.source().Latest(ctx, true); err != nil || r.Version != "0.3.0-rc.1" || !r.Prerelease {
		t.Fatalf("with pre-releases: %+v %v", r, err)
	}
	// A stable build is offered stable releases; a pre-release build
	// pre-releases too; a dev build only stable ones.
	for current, want := range map[string]string{"0.1.0": "0.2.0", "0.2.0-rc.1": "0.3.0-rc.1", "0.0.0-dev": "0.2.0"} {
		r, newer, err := g.source().Check(ctx, current)
		if err != nil || r.Version != want || !newer {
			t.Errorf("Check(%s) = %s %t %v", current, r.Version, newer, err)
		}
	}
	if _, newer, _ := g.source().Check(ctx, "0.2.0"); newer {
		t.Error("0.2.0 is not newer than itself")
	}
}

func TestPrivateReleasesNeedTheToken(t *testing.T) {
	g := newFakeGitHub(t)
	g.release("v0.2.0", false, false, true, map[string]string{BinaryName("0.2.0"): "two"})
	g.token = "secret"
	src := g.source()
	src.Token = nil
	if _, err := src.Latest(context.Background(), false); err == nil || !strings.Contains(err.Error(), "GH_TOKEN") {
		t.Fatalf("without the token: %v", err)
	}
	if r, err := g.source().Latest(context.Background(), false); err != nil || r.Version != "0.2.0" {
		t.Fatalf("with the token: %+v %v", r, err)
	}
}

// exeIn writes a stand-in executable in a new directory.
func exeIn(t *testing.T, body string) string {
	exe := filepath.Join(t.TempDir(), "aliceloop.exe")
	if err := os.WriteFile(exe, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInstallSwapsTheExecutable(t *testing.T) {
	g := newFakeGitHub(t)
	g.token = "secret"
	g.release("v0.2.0", false, false, true, map[string]string{BinaryName("0.2.0"): "new binary"})
	ctx := context.Background()
	r, err := g.source().Latest(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	exe := exeIn(t, "old binary")
	var stages []string
	if err := g.source().Install(ctx, r, exe, func(stage, _ string, _, _ int64) { stages = append(stages, stage) }); err != nil {
		t.Fatal(err)
	}
	if read(t, exe) != "new binary" || read(t, exe+".old") != "old binary" {
		t.Fatalf("exe %q, old %q", read(t, exe), read(t, exe+".old"))
	}
	if _, err := os.Stat(exe + ".new"); !os.IsNotExist(err) {
		t.Errorf("exe.new left behind: %v", err)
	}
	if len(stages) == 0 || stages[len(stages)-1] != "verify" {
		t.Errorf("stages %v", stages)
	}
	for _, s := range g.seen {
		if !strings.HasSuffix(s, " Bearer secret") {
			t.Errorf("request without the token: %s", s)
		}
	}
	// A second update parks the running .old under a name of its own
	// only when it cannot be removed; here it can.
	os.WriteFile(filepath.Join(filepath.Dir(exe), "aliceloop.exe.123.old"), nil, 0o600)
	os.WriteFile(filepath.Join(filepath.Dir(exe), "other.exe.old"), nil, 0o600)
	Cleanup(exe)
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), "*"))
	if len(left) != 2 || read(t, exe) != "new binary" {
		t.Errorf("after Cleanup: %v", left)
	}
}

func TestInstallChecksSHA256SUMS(t *testing.T) {
	g := newFakeGitHub(t)
	bin := BinaryName("0.2.0")
	g.release("v0.2.0", false, false, false, map[string]string{bin: "new binary", "SHA256SUMS": hexSum("new binary") + " *" + bin + "\n" + hexSum("x") + "  other\n"})
	g.release("v0.3.0", false, false, false, map[string]string{BinaryName("0.3.0"): "tampered", "SHA256SUMS": hexSum("new binary") + "  " + BinaryName("0.3.0") + "\n"})
	g.release("v0.4.0", false, false, false, map[string]string{BinaryName("0.4.0"): "unchecked"})
	ctx := context.Background()
	install := func(version string) (string, error) {
		exe := exeIn(t, "old binary")
		for _, rel := range g.releases {
			if rel["tag_name"] == "v"+version {
				g.releases = []map[string]any{rel}
				break
			}
		}
		r, err := g.source().Latest(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		err = g.source().Install(ctx, r, exe, nil)
		entries, _ := os.ReadDir(filepath.Dir(exe))
		if err != nil && (len(entries) != 1 || read(t, exe) != "old binary") {
			t.Errorf("%s: a refused install changed the directory: %d entries, exe %q", version, len(entries), read(t, exe))
		}
		return read(t, exe), err
	}
	all := g.releases
	if got, err := install("0.2.0"); err != nil || got != "new binary" {
		t.Errorf("0.2.0: %q %v", got, err)
	}
	g.releases = all
	if _, err := install("0.3.0"); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Errorf("0.3.0: %v", err)
	}
	g.releases = all
	if _, err := install("0.4.0"); err == nil || !strings.Contains(err.Error(), "no checksum") {
		t.Errorf("0.4.0: %v", err)
	}
	if err := g.source().Install(ctx, Release{Tag: "v9.0.0", Version: "9.0.0"}, exeIn(t, "x"), nil); err == nil || !strings.Contains(err.Error(), BinaryName("9.0.0")) {
		t.Errorf("no binary: %v", err)
	}
}
