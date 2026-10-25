package planner

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func tapeFixture(t *testing.T) (recipe.Tape, string) {
	t.Helper()
	dir := t.TempDir()
	tape := recipe.NewTape("bench", "gate waypoint", "human")
	tape.Window, tape.Width, tape.Height = "原神", 1920, 1080
	tape.Steps = []recipe.Step{
		{Action: "key_down", Key: "W", Timing: "exact"},
		{Action: "wait", DurationMS: 1200, Timing: "exact"},
		{Action: "key_up", Key: "W", Timing: "exact"},
		{Action: "mouse_move_rel", DX: 90, DurationMS: 200, Timing: "exact"},
		{Action: "key_tap", Key: "F", Timing: "exact"},
	}
	for i, after := range []int{-1, 1, 4} {
		name := "00000" + string(rune('0'+i)) + ".png"
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		readings := map[string]string{"prompt": ""}
		if after == 4 {
			readings["prompt"] = "F 合成"
		}
		tape.Frames = append(tape.Frames, recipe.TapeFrame{AtMS: i * 700, File: name, AfterStep: after, Readings: readings, Motion: .2})
	}
	return tape, dir
}

const tapeRecipeYAML = `version: "1.0"
name: bench_walk
target: {driver: sim}
perception:
  rois:
    prompt: {rect: [0, 0, 1, 0.2], type: ocr_text}
stages:
  - id: approach
    until: {roi: prompt, contains: "合成"}
    reference: {frame: 2, note: bench prompt visible}
  - id: craft
choices:
  - id: walk
    stage: approach
    description: walk from the gate to the bench
    moves: true
    steps:
      - {action: tape, from: 0, to: 3}
  - id: interact
    stage: craft
    description: open the bench
    complete: true
    steps:
      - {action: tape, from: 4, to: 4}
`

func TestExpandTapeStepsAndReferences(t *testing.T) {
	tape, dir := tapeFixture(t)
	tc := TapeCompile{Tape: tape, Dir: dir, Path: "bench.tape.json", FrameRef: func(file string) string { return "bench.tape.frames/" + file }}
	out, err := expandTape(tapeRecipeYAML, tc)
	if err != nil {
		t.Fatal(err)
	}
	r, err := recipe.Parse([]byte(out))
	if err != nil {
		t.Fatalf("expanded recipe invalid: %v\n%s", err, out)
	}
	if len(r.Choices[0].Steps) != 4 || r.Choices[0].Steps[1].DurationMS != 1200 || r.Choices[0].Steps[1].Timing != "exact" || len(r.Choices[1].Steps) != 1 || r.Choices[1].Steps[0].Key != "F" {
		t.Fatalf("steps not expanded: %+v", r.Choices)
	}
	ref := r.Stages[0].Reference
	if ref == nil || ref.Tape != "bench.tape.json" || ref.Frame != "bench.tape.frames/000002.png" || ref.Readings["prompt"] != "F 合成" || ref.Note != "bench prompt visible" {
		t.Fatalf("reference not stored: %+v", ref)
	}
	// The tape's window size becomes the reference size so recorded
	// positions scale to the live window; the YAML's own target survives.
	if r.Target.Driver != "sim" || r.Target.ScreenWidth != 1920 || r.Target.ScreenHeight != 1080 || r.Target.WindowTitle != "原神" {
		t.Fatalf("target not taken from the tape: %+v", r.Target)
	}
	for name, bad := range map[string]string{
		"range":  strings.Replace(tapeRecipeYAML, "to: 3}", "to: 9}", 1),
		"frame":  strings.Replace(tapeRecipeYAML, "frame: 2", "frame: 7", 1),
		"nonint": strings.Replace(tapeRecipeYAML, "from: 0, to: 3", "from: a, to: 3", 1),
	} {
		if _, err := expandTape(bad, tc); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func TestCompileWithTapeSendsKeyFramesAndExpands(t *testing.T) {
	tape, dir := tapeFixture(t)
	var system string
	var images, texts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var in struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(req.Body).Decode(&in)
		system = in.Messages[0].Content.(string)
		if parts, ok := in.Messages[len(in.Messages)-1].Content.([]any); ok {
			for _, p := range parts {
				switch p.(map[string]any)["type"] {
				case "image_url":
					images++
				case "text":
					texts++
				}
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": tapeRecipeYAML}}}})
	}))
	defer srv.Close()
	p := Planner{BaseURL: srv.URL, Model: "local"}
	r, err := p.CompileWithOptions(context.Background(), "walk from the gate waypoint to the crafting bench", CompileOptions{Tape: &TapeCompile{Tape: tape, Dir: dir, Path: "bench.tape.json"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(system, "A TAPE is attached") || images != 3 || texts < 4 {
		t.Fatalf("system has guide=%t images=%d texts=%d", strings.Contains(system, "A TAPE is attached"), images, texts)
	}
	if len(r.Choices[0].Steps) != 4 || r.Stages[0].Reference == nil || !strings.HasSuffix(filepath.ToSlash(r.Stages[0].Reference.Frame), "/000002.png") {
		t.Fatalf("compiled recipe: %+v", r)
	}
	if _, err := p.CompileWithOptions(context.Background(), "x", CompileOptions{Tape: &TapeCompile{Tape: tape, Dir: dir}, BaseRecipe: r}); err == nil {
		t.Fatal("tape combined with a base recipe")
	}
}

func TestRecoverWithReferenceSendsBothImages(t *testing.T) {
	var images int
	var sawNote bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var in struct {
			Messages []struct {
				Content any `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(req.Body).Decode(&in)
		for _, p := range in.Messages[1].Content.([]any) {
			m := p.(map[string]any)
			if m["type"] == "image_url" {
				images++
			}
			if text, _ := m["text"].(string); strings.Contains(text, "reference frame") && strings.Contains(text, "prompt=F 合成") {
				sawNote = true
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"reason":"the bench is to the left","needs_user":false,"steps":[{"action":"key_tap","key":"A"}]}`}}}})
	}))
	defer srv.Close()
	p := Planner{BaseURL: srv.URL, Model: "local"}
	rec, err := p.RecoverWithReference(context.Background(), `{}`, []byte("current"), []byte("reference"), "prompt=F 合成", "stage approach exceeded 6000ms")
	if err != nil || len(rec.Steps) != 1 || images != 2 || !sawNote {
		t.Fatalf("rec=%+v err=%v images=%d note=%t", rec, err, images, sawNote)
	}
}
