package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/config"
)

// TestSightReplaysFramesAndLogsEveryBox: a directory of frames goes
// through a running service; the log holds each frame's boxes in the
// frame's pixels, the kept frames are named in it, and the summary counts.
func TestSightReplaysFramesAndLogsEveryBox(t *testing.T) {
	frames := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/health":
			fmt.Fprint(w, `{"service":"aliceloop-sight","model":"plates.onnx","names":["mob_plate","other_plate"],"input":[8,8],"provider":"CPUExecutionProvider"}`)
		case "/detect":
			frames++
			if len(body) != 8*8*3 || r.URL.Query().Get("conf") != "0.400" {
				w.WriteHeader(400)
				fmt.Fprintf(w, `{"error":"%d bytes, conf %s"}`, len(body), r.URL.Query().Get("conf"))
				return
			}
			if frames == 1 {
				fmt.Fprint(w, `{"boxes":[],"ms":3}`)
				return
			}
			// the 16x8 frame is at half size, two rows down
			fmt.Fprint(w, `{"boxes":[[0,0.9,2,3,4,4],[1,0.5,0,2,1,3]],"ms":4}`)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	for _, name := range []string{"a.png", "b.png", "c.png"} {
		writePNG(t, filepath.Join(dir, name), 16, 8)
	}
	log, keep := filepath.Join(t.TempDir(), "sight.jsonl"), filepath.Join(t.TempDir(), "kept")
	var out bytes.Buffer
	err := sightCommand(context.Background(), []string{"--frames", dir, "--server", srv.URL, "--conf", "0.4", "--out", log,
		"--save", keep, "--save-every-ms", "0"}, config.Config{}, &out)
	if err != nil {
		t.Fatal(err, out.String())
	}
	f, err := os.Open(log)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var rows []sightRow
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var r sightRow
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, r)
	}
	if len(rows) != 3 || len(rows[0].Boxes) != 0 || len(rows[1].Boxes) != 2 || rows[1].Source != "b.png" || rows[1].Size != [2]int{16, 8} {
		t.Fatalf("rows %+v", rows)
	}
	if b := rows[1].Boxes[0]; b.Class != "mob_plate" || b.X != 4 || b.Y != 2 || b.W != 4 || b.H != 2 {
		t.Fatalf("box %+v", b)
	}
	kept, _ := filepath.Glob(filepath.Join(keep, "*.jpg"))
	named := 0
	for _, r := range rows {
		if r.Saved != "" {
			named++
			if _, err := os.Stat(filepath.Join(keep, r.Saved)); err != nil {
				t.Fatalf("the log names %s: %v", r.Saved, err)
			}
		}
	}
	if len(kept) == 0 || len(kept) != named {
		t.Fatalf("%d frames kept, %d named", len(kept), named)
	}
	for _, want := range []string{"detector plates.onnx on CPUExecutionProvider: input 8x8, classes mob_plate, other_plate",
		"3 frames", "mob_plate: 2 boxes, on 2 frames of 3", "other_plate: 2 boxes, on 2 frames of 3"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestSightRefusesWhatItCannotRun(t *testing.T) {
	ctx := context.Background()
	for _, args := range [][]string{{}, {"m.onnx"}, {"m.onnx", "--window", "a", "--frames", "b"}, {"--frames", "b"},
		{"m.onnx", "--frames", "b", "--server", "http://127.0.0.1:1"}} {
		if err := sightCommand(ctx, args, config.Config{}, io.Discard); err == nil || !strings.HasPrefix(err.Error(), "usage:") {
			t.Fatalf("%q: %v", args, err)
		}
	}
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "a.png"), 4, 4)
	model := filepath.Join(dir, "m.onnx")
	if err := os.WriteFile(model, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := sightCommand(ctx, []string{model, "--frames", dir, "--out", filepath.Join(dir, "l.jsonl")}, config.Config{}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "model_python") {
		t.Fatalf("no interpreter: %v", err)
	}
}

func TestSightSummaryLeavesTheWarmUpOut(t *testing.T) {
	var rows []sightRow
	at := time.Unix(100, 0)
	for i := range 25 {
		r := sightRow{At: at.Add(time.Duration(i) * 50 * time.Millisecond), RoundMS: 10, ModelMS: 6}
		if i < 5 {
			r.RoundMS = 400
		}
		rows = append(rows, r)
	}
	got := sightSummary(rows)
	for _, want := range []string{"25 frames in 1.2 s (20.0 a second)", "median 10.0 ms, 95% within 10.0 ms, worst 10.0 ms; in the model: median 6.0 ms",
		"no boxes on any frame"} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary lacks %q:\n%s", want, got)
		}
	}
	if sightSummary(nil) != "no frames\n" {
		t.Fatal("no frames")
	}
	if m := sightModel("plates"); !strings.HasSuffix(filepath.ToSlash(m), "/sight/models/plates.onnx") || sightModel("a/b.onnx") != "a/b.onnx" {
		t.Fatalf("model path %s", m)
	}
}
