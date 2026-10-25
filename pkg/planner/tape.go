package planner

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/recipe"
	"gopkg.in/yaml.v3"
)

// TapeCompile attaches a recording to a compilation. The model sees the step
// timeline and the key frames, and returns a recipe whose stages reference
// tape step ranges and frames; the compiler expands both.
type TapeCompile struct {
	Tape recipe.Tape
	// Dir holds the tape's frame files.
	Dir string
	// Path is recorded in stage references as the tape's location.
	Path string
	// FrameRef maps a frame file to the path a stage reference should store,
	// usually relative to the output recipe. Nil stores the file inside Dir.
	FrameRef func(file string) string
	// MaxFrames bounds the key frames sent to the model (default 12).
	MaxFrames int
}

const defaultTapeFrames = 12

const tapeGuide = `
A TAPE is attached: a reference recording of a person (or an earlier run) doing the task once, with numbered input steps and key frames showing the screen along the way. Compile it; never return the tape as one macro.
- Split the tape into ordered stages at the points where a key frame shows an observable state change. Each stage's until is a checkpoint condition on declared ROIs whose readings in that frame prove the state: prefer text the readings contain; use color or motion only where no text exists. Declare the ROIs you need under perception.rois with normalized rects taken from the frame layout.
- Each stage gets exactly one choice. Its steps reference the recorded inputs as {action: tape, from: I, to: J}: inclusive step indices, in order, covering the tape without gaps or overlap. The compiler expands them with their exact timing; do not retype or change timings. Mark locomotion choices moves: true.
- Give each stage reference: {frame: K} naming the key frame index that shows its checkpoint; the compiler stores the frame and its readings for recovery.
- Add escalation (stage_timeout_ms about three times the segment's duration, no_change_repeats: 3, unknown_screen_ms: 10000) and a plan.
- Where no frame shows a distinct state for a stretch, keep that segment under six seconds and say in the stage description that its checkpoint is weak. If the tape has no frames, return the needs_user JSON asking for a recording with frames.
- Tape positions (tap, swipe, wheel x/y) are client pixels of the recording window; the compiler sets target.window_title and target.screen_width/height from the tape so they scale to the live window. Write ROI rects normalized (0–1), never in pixels, so a resized window keeps them valid.`

// tapeContent renders the timeline and key frames as user message parts.
func tapeContent(tc TapeCompile) ([]any, []int, error) {
	t := tc.Tape
	if err := t.Validate(); err != nil {
		return nil, nil, err
	}
	max := tc.MaxFrames
	if max <= 0 {
		max = defaultTapeFrames
	}
	var b strings.Builder
	fmt.Fprintf(&b, "TAPE %q (source %s", t.Name, t.Source)
	if t.Anchor != "" {
		fmt.Fprintf(&b, ", reset point: %s", t.Anchor)
	}
	if t.Window != "" {
		fmt.Fprintf(&b, ", window %q %dx%d", t.Window, t.Width, t.Height)
	}
	starts := recipe.StepStartsMS(t.Steps)
	total := 0
	if n := len(starts); n > 0 {
		total = starts[n-1] + recipe.StepDurationMS(t.Steps[n-1])
	}
	fmt.Fprintf(&b, "), %d steps over %dms, %d frames.\nSteps (index: t_ms action detail):\n", len(t.Steps), total, len(t.Frames))
	for i, s := range t.Steps {
		fmt.Fprintf(&b, "%d: %d %s", i, starts[i], s.Action)
		if s.Key != "" {
			fmt.Fprintf(&b, " %s", s.Key)
		}
		if s.Action == "mouse_move_rel" {
			fmt.Fprintf(&b, " dx=%d dy=%d", s.DX, s.DY)
		}
		if s.Action == "wheel" {
			fmt.Fprintf(&b, " dy=%d", s.DY)
		}
		if s.Action == "tap" {
			fmt.Fprintf(&b, " x=%d y=%d", s.X, s.Y)
		}
		if d := recipe.StepDurationMS(s); d > 0 {
			fmt.Fprintf(&b, " %dms", d)
		}
		b.WriteByte('\n')
	}
	keys := t.KeyFrames(max, .01)
	parts := []any{map[string]string{"type": "text", "text": b.String()}}
	for _, k := range keys {
		f := t.Frames[k]
		readings, _ := json.Marshal(sortedReadings(f.Readings))
		text := fmt.Sprintf("Key frame %d at %dms, after step %d, readings %s", k, f.AtMS, f.AfterStep, readings)
		parts = append(parts, map[string]string{"type": "text", "text": text})
		png, err := os.ReadFile(filepath.Join(tc.Dir, f.File))
		if err != nil {
			parts = append(parts, map[string]string{"type": "text", "text": "(frame image unavailable: " + err.Error() + ")"})
			continue
		}
		parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)}})
	}
	return parts, keys, nil
}

func sortedReadings(m map[string]string) map[string]string {
	out := map[string]string{}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out[k] = m[k]
	}
	return out
}

// expandTape replaces {action: tape, from, to} steps with the recorded steps
// and integer stage references with the stored frame, before validation.
func expandTape(body string, tc TapeCompile) (string, error) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
		return "", fmt.Errorf("planner produced invalid YAML: %w", err)
	}
	if doc == nil {
		return "", fmt.Errorf("planner produced an empty recipe")
	}
	// Recorded positions are client pixels of the recording window. The tape's
	// size becomes the recipe's reference size, so they scale to the live
	// window instead of binding the run to the recording's size.
	target, _ := doc["target"].(map[string]any)
	if target == nil {
		target = map[string]any{"driver": "auto", "platform": "windows"}
		doc["target"] = target
	}
	if tc.Tape.Window != "" && target["window_title"] == nil {
		target["window_title"] = tc.Tape.Window
	}
	if tc.Tape.Width > 0 && tc.Tape.Height > 0 && target["screen_width"] == nil && target["screen_height"] == nil {
		target["screen_width"], target["screen_height"] = tc.Tape.Width, tc.Tape.Height
	}
	choices, _ := doc["choices"].([]any)
	for ci, raw := range choices {
		choice, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		steps, _ := choice["steps"].([]any)
		var expanded []any
		for _, rawStep := range steps {
			step, ok := rawStep.(map[string]any)
			if !ok || step["action"] != "tape" {
				expanded = append(expanded, rawStep)
				continue
			}
			from, okFrom := asInt(step["from"])
			to, okTo := asInt(step["to"])
			if !okFrom || !okTo {
				return "", fmt.Errorf("choice %d: tape step needs integer from and to", ci)
			}
			segment, err := tc.Tape.StepsBetween(from, to)
			if err != nil {
				return "", fmt.Errorf("choice %d: %w", ci, err)
			}
			for _, s := range segment {
				s.Timing = "exact"
				m, err := toMap(s)
				if err != nil {
					return "", err
				}
				expanded = append(expanded, m)
			}
		}
		choice["steps"] = expanded
	}
	stages, _ := doc["stages"].([]any)
	for si, raw := range stages {
		stage, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		ref, ok := stage["reference"].(map[string]any)
		if !ok {
			continue
		}
		k, isIndex := asInt(ref["frame"])
		if !isIndex {
			continue
		}
		if k < 0 || k >= len(tc.Tape.Frames) {
			return "", fmt.Errorf("stage %d references frame %d; tape has %d", si, k, len(tc.Tape.Frames))
		}
		f := tc.Tape.Frames[k]
		file := filepath.Join(tc.Dir, f.File)
		if tc.FrameRef != nil {
			file = tc.FrameRef(f.File)
		}
		stored := map[string]any{"tape": tc.Path, "frame": filepath.ToSlash(file)}
		if len(f.Readings) > 0 {
			stored["readings"] = sortedReadings(f.Readings)
		}
		if note, ok := ref["note"]; ok {
			stored["note"] = note
		}
		stage["reference"] = stored
	}
	out, err := yaml.Marshal(doc)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		if n == float64(int(n)) {
			return int(n), true
		}
	}
	return 0, false
}

func toMap(s recipe.Step) (map[string]any, error) {
	b, err := yaml.Marshal(s)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := yaml.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}
