package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/config"
)

func writePNG(t *testing.T, path string, w, h int) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
}

func TestLocateReplaysFramesAndLogsEveryFix(t *testing.T) {
	var hud []any
	frames := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/health":
			fmt.Fprint(w, `{"service":"aliceloop-map3d","keyframes":3,"device":"cpu"}`)
		case "/config":
			var cfg map[string]any
			_ = json.Unmarshal(body, &cfg)
			hud, _ = cfg["hud"].([]any)
			fmt.Fprint(w, `{"config":{}}`)
		case "/locate":
			frames++
			if len(body) != 8*4*4 {
				w.WriteHeader(400)
				fmt.Fprintf(w, `{"error":"%d bytes"}`, len(body))
				return
			}
			if frames == 1 {
				fmt.Fprint(w, `{"state":"lost","mode":"retrieve","inliers":9,"ms":{"total":300}}`)
				return
			}
			fmt.Fprint(w, `{"state":"located","mode":"track","inliers":900,"position":[1,2,3],"forward":[0,0,-1],"yaw_deg":2,"pitch_deg":-10,"route_t":1925.5,"route_offset":0.5,"ms":{"total":150}}`)
		}
	}))
	defer srv.Close()
	home := t.TempDir()
	mapDir := filepath.Join(home, "clione")
	if err := os.MkdirAll(mapDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mapDir, "map.json"), []byte(`{"version":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	fdir := filepath.Join(home, "frames")
	if err := os.MkdirAll(fdir, 0o755); err != nil {
		t.Fatal(err)
	}
	writePNG(t, filepath.Join(fdir, "r1_00001.png"), 8, 4)
	writePNG(t, filepath.Join(fdir, "r1_00000.png"), 8, 4)
	if err := os.WriteFile(filepath.Join(fdir, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	hudFile := filepath.Join(home, "hud.json")
	if err := os.WriteFile(hudFile, []byte(`{"width":1920,"height":1080,"boxes":[[0,0,480,108]]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(home, "log.jsonl")
	var stdout bytes.Buffer
	err := locate(context.Background(), []string{mapDir, "--frames", fdir, "--hud", hudFile, "--hfov", "74.8",
		"--server", srv.URL, "--out", out}, config.Config{}, &stdout)
	if err != nil {
		t.Fatal(err)
	}
	if len(hud) != 1 || fmt.Sprint(hud[0]) != "[0 0 0.25 0.1]" {
		t.Fatalf("hud sent %v", hud)
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var rows []locateRow
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var r locateRow
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, r)
	}
	if len(rows) != 2 || rows[0].Source != "r1_00000.png" || rows[0].State != "lost" || rows[1].T != 0.1 || !rows[1].Located() || rows[1].RouteT != 1925.5 {
		t.Fatalf("rows %+v", rows)
	}
	text := stdout.String()
	if !strings.Contains(text, "2 frames: 1 located, 0 uncertain, 1 lost; AnyLoc retrieval on 0") || !strings.Contains(text, "r1_00000.png lost") {
		t.Fatalf("stdout:\n%s", text)
	}
}

func TestLocateRefusesBadArguments(t *testing.T) {
	ctx := context.Background()
	for _, args := range [][]string{
		{},
		{"m"},
		{"m", "--frames", "a", "--window", "b"},
	} {
		if err := locate(ctx, args, config.Config{}, io.Discard); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Fatalf("%q: %v", args, err)
		}
	}
	if err := locate(ctx, []string{t.TempDir(), "--frames", "x"}, config.Config{}, io.Discard); err == nil || !strings.Contains(err.Error(), "not a route map") {
		t.Fatalf("no map.json: %v", err)
	}
	if _, err := readHUD(writeTemp(t, `{"boxes":[[0,0,1,1]]}`)); err == nil {
		t.Fatal("pixel boxes without a size were accepted")
	}
	if b, err := readHUD(writeTemp(t, `{"hud":[[0,0,0.5,0.1]]}`)); err != nil || b[0][2] != 0.5 {
		t.Fatalf("fraction boxes %v %v", b, err)
	}
	if got := mapDir("clione-v2"); got != filepath.Join(config.HomeDir(), "maps", "clione-v2") {
		t.Fatalf("map name %s", got)
	}
	if got := clock(1931.45); got != "32:11.4" && got != "32:11.5" {
		t.Fatalf("clock %s", got)
	}
}

func writeTemp(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "f.json")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}
