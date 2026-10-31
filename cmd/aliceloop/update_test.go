package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/update"
)

// fakeReleases points releases at a release API with v0.2.0 alone and
// makes this build version for the test.
func fakeReleases(t *testing.T, v string) {
	bin := update.BinaryName("0.2.0")
	sum := sha256.Sum256([]byte("new binary"))
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/o/r/releases":
			json.NewEncoder(w).Encode([]map[string]any{{"tag_name": "v0.2.0", "html_url": "https://example.test/v0.2.0",
				"assets": []map[string]any{{"name": bin, "size": 10, "digest": "sha256:" + hex.EncodeToString(sum[:]), "url": srv.URL + "/assets/1"}}}})
		case "/assets/1":
			w.Write([]byte("new binary"))
		default:
			http.NotFound(w, r)
		}
	}))
	oldSrc, oldV := releases, version
	releases, version = update.Source{Repo: "o/r", API: srv.URL, Client: srv.Client()}, v
	t.Cleanup(func() {
		releases, version = oldSrc, oldV
		srv.Close()
	})
}

func TestUpdateCommand(t *testing.T) {
	ctx := context.Background()
	exe := filepath.Join(t.TempDir(), "aliceloop.exe")
	os.WriteFile(exe, []byte("old binary"), 0o755)
	read := func() string { b, _ := os.ReadFile(exe); return string(b) }

	fakeReleases(t, "0.2.0")
	var out bytes.Buffer
	if err := updateCommand(ctx, &out, nil, exe); err != nil || !strings.Contains(out.String(), "up to date") {
		t.Fatalf("current: %v\n%s", err, out.String())
	}
	fakeReleases(t, "0.1.0")
	out.Reset()
	if err := updateCommand(ctx, &out, []string{"--check"}, exe); err != nil || !strings.Contains(out.String(), "0.2.0 is available") || read() != "old binary" {
		t.Fatalf("--check: %v\n%s", err, out.String())
	}
	fakeReleases(t, "0.0.0-dev")
	if err := updateCommand(ctx, &out, nil, exe); err == nil || !strings.Contains(err.Error(), "built from source") || read() != "old binary" {
		t.Fatalf("a dev build: %v", err)
	}
	fakeReleases(t, "0.1.0")
	out.Reset()
	if err := updateCommand(ctx, &out, nil, exe); err != nil || read() != "new binary" || !strings.Contains(out.String(), "updated "+exe+" to 0.2.0") {
		t.Fatalf("install: %v %q\n%s", err, read(), out.String())
	}
}
