package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/rehearse"
)

func writeBlankPNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{9, 9, 9, 255})
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestRehearsalFramesAreListedAndScaledToTheClient(t *testing.T) {
	dir := t.TempDir()
	writeBlankPNG(t, filepath.Join(dir, "000002.png"), 1920, 1080)
	writeBlankPNG(t, filepath.Join(dir, "000001.png"), 1920, 1080)
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	frames, err := listFrames(dir, 30, 2.5)
	if err != nil || len(frames) != 2 || frames[0].T != 30 || frames[1].T != 32.5 || !strings.HasSuffix(frames[0].Path, "000001.png") {
		t.Fatalf("%+v %v", frames, err)
	}
	// a 1080p video frame becomes the recipe's 1440p client
	img, err := loadFrame(frames[0].Path, image.Pt(2560, 1440))
	if err != nil || img.Bounds().Dx() != 2560 || img.Bounds().Dy() != 1440 {
		t.Fatalf("%v %v", img.Bounds(), err)
	}
	// another shape is refused: the recipe's boxes would land elsewhere
	writeBlankPNG(t, filepath.Join(dir, "wide.png"), 2560, 1080)
	if _, err := loadFrame(filepath.Join(dir, "wide.png"), image.Pt(2560, 1440)); err == nil || !strings.Contains(err.Error(), "shape") {
		t.Fatalf("a 21:9 frame for a 16:9 recipe: %v", err)
	}
}

func TestRehearsalIsReadBackAsABaseline(t *testing.T) {
	dir := t.TempDir()
	ds := []rehearse.Decision{{T: 0, State: "Talk", Action: "a"}, {T: 2, State: "Go", Action: "b"}}
	scores := []rehearse.Score{{T: 2, State: "Go", Action: "b", Score: 3, Should: "talk"}}
	if err := writeJSONL(filepath.Join(dir, "decisions.jsonl"), ds); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONL(filepath.Join(dir, "scores.jsonl"), scores); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "summary.json"), []byte(`{"mean": 3, "low": 1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := readRehearsal(dir)
	if err != nil || len(r.Decisions) != 2 || r.Summary.Low != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	v := r.verdicts()
	if s, ok := v[ds[1].Key()]; !ok || s.Score != 3 {
		t.Fatalf("verdicts %v", v)
	}
	if _, ok := v[ds[0].Key()]; ok {
		t.Fatal("a decision that was not judged has a verdict")
	}
}

func TestRehearseSaysWhatItNeeds(t *testing.T) {
	var out bytes.Buffer
	for _, args := range [][]string{{}, {"recipe"}, {"recipe", "--video", "a.mkv", "--frames", "dir"}, {"recipe", "--frames", "d", "--every", "0"}} {
		if err := rehearseCommand(context.Background(), args, config.Config{}, &out); err == nil || !strings.Contains(err.Error(), "usage: aliceloop rehearse") {
			t.Fatalf("%v: %v", args, err)
		}
	}
}

// TestRehearseDecidesFramesThroughMaa is the whole decide step on the
// Aion 2 main quest recipe: two frames of nothing, read by the recipe's
// own Maa pipeline, end on the loop's catch-all wait. It needs the Maa
// runtime and its OCR models, and skips without them.
func TestRehearseDecidesFramesThroughMaa(t *testing.T) {
	rt := maaext.DefaultRuntime()
	if err := rt.Load(); err != nil {
		if errors.Is(err, maaext.ErrUnavailable) {
			t.Skipf("MaaFramework runtime not installed: %v", err)
		}
		t.Fatal(err)
	}
	if rt.Resource() == "" {
		t.Skip("no OCR models")
	}
	frames, out := t.TempDir(), t.TempDir()
	for _, name := range []string{"000001.png", "000002.png"} {
		writeBlankPNG(t, filepath.Join(frames, name), 1920, 1080)
	}
	c := config.Config{RuntimeDir: rt.RuntimeDir, MAALibPath: rt.LibraryPath, MAAResourcePath: rt.ResourcePath}
	var log bytes.Buffer
	args := []string{filepath.Join("..", "..", "examples", "aion2_main_quest"), "--frames", frames, "--out", out}
	if err := rehearseCommand(context.Background(), args, c, &log); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	r, err := readRehearsal(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Decisions) != 2 || r.Summary.Frames != 2 {
		t.Fatalf("%d decisions, summary %+v", len(r.Decisions), r.Summary)
	}
	for _, d := range r.Decisions {
		if d.State != "MQ.Wait" || len(d.Errors) > 0 {
			t.Fatalf("a blank frame: %+v", d)
		}
	}
}
