package maaext

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func archive(t *testing.T, name string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, e := w.Create(name)
	if e != nil {
		t.Fatal(e)
	}
	f.Write([]byte("fixture library"))
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func TestRuntimeInstallationAndArchiveBoundary(t *testing.T) {
	payload := archive(t, "bin/"+LibraryName())
	digest := sha256.Sum256(payload)
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/asset.zip":
			w.Write(payload)
			return
		case "/ocr/det.onnx", "/ocr/rec.onnx", "/ocr/keys.txt":
			w.Write([]byte("ocr-model-fixture"))
			return
		}
		platform := map[string]string{"darwin": "macos", "windows": "win", "linux": "linux"}[runtime.GOOS]
		arch := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[runtime.GOARCH]
		json.NewEncoder(w).Encode(map[string]any{"tag_name": "v5.0.0", "assets": []any{map[string]any{"name": "MAA-" + platform + "-" + arch + "-v5.0.0.zip", "browser_download_url": server.URL + "/asset.zip", "digest": "sha256:" + hex.EncodeToString(digest[:])}}})
	}))
	defer server.Close()
	dir := t.TempDir()
	path, e := (Installer{ReleaseURL: server.URL, OCRBaseURL: server.URL + "/ocr", IncludeOCR: true}).Install(context.Background(), dir)
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(path)
	if e != nil || string(b) != "fixture library" {
		t.Fatalf("installed bytes=%s err=%v", b, e)
	}
	resolved, e := FindLibrary(dir, "")
	if e != nil || resolved != path {
		t.Fatalf("installed manifest not resolved: %s %v", resolved, e)
	}
	if res := FindResource(dir, ""); res == "" {
		t.Fatal("installed OCR resource bundle not found")
	}
	bad := filepath.Join(t.TempDir(), "bad.zip")
	os.WriteFile(bad, archive(t, "../escaped"), 0600)
	if e = extractZip(context.Background(), bad, t.TempDir()); e == nil {
		t.Fatal("zip traversal accepted")
	}
}
