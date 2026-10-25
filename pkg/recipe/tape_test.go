package recipe

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tapeFixture() Tape {
	t := NewTape("bench", "mondstadt gate", "human")
	t.Steps = []Step{
		{Action: "key_down", Key: "W", Timing: "exact"},
		{Action: "wait", DurationMS: 1000, Timing: "exact"},
		{Action: "key_up", Key: "W", Timing: "exact"},
		{Action: "key_tap", Key: "F", Timing: "exact"},
	}
	t.Frames = []TapeFrame{
		{AtMS: 0, File: "000000.png", AfterStep: -1, Readings: map[string]string{"prompt": ""}},
		{AtMS: 300, File: "000001.png", AfterStep: 1, Motion: .2},
		{AtMS: 1200, File: "000002.png", AfterStep: 3, Readings: map[string]string{"prompt": "F 合成"}, Motion: .05},
	}
	return t
}

func TestTapeValidateAndRoundTrip(t *testing.T) {
	tape := tapeFixture()
	if err := tape.Validate(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "bench.tape.json")
	if err := SaveTape(path, tape); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadTape(path)
	if err != nil || loaded.Name != "bench" || len(loaded.Steps) != 4 || len(loaded.Frames) != 3 || loaded.Frames[2].Readings["prompt"] != "F 合成" {
		t.Fatalf("round trip: %+v %v", loaded, err)
	}
	if FramesDir(path) != filepath.Join(filepath.Dir(path), "bench.tape.frames") {
		t.Fatalf("frames dir %q", FramesDir(path))
	}
	cases := map[string]func(*Tape){
		"version":          func(x *Tape) { x.Version = "2" },
		"empty":            func(x *Tape) { x.Steps, x.Frames = nil, nil },
		"absolute frame":   func(x *Tape) { x.Frames[0].File = filepath.Join(t.TempDir(), "a.png") },
		"parent frame":     func(x *Tape) { x.Frames[0].File = "../a.png" },
		"frame order":      func(x *Tape) { x.Frames[1].AtMS = 5000 },
		"after_step range": func(x *Tape) { x.Frames[1].AfterStep = 9 },
		"observation step": func(x *Tape) {
			x.Steps = append(x.Steps, Step{Action: "wait_until", Until: &Condition{ROI: "p", NotEmpty: true}, TimeoutMS: 5})
		},
		"text lookup step": func(x *Tape) { x.Steps = append(x.Steps, Step{Action: "tap_text", Text: "x"}) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			x := tapeFixture()
			mutate(&x)
			if x.Validate() == nil {
				t.Fatal("invalid tape accepted")
			}
		})
	}
}

func TestTapeTimelineHelpers(t *testing.T) {
	tape := tapeFixture()
	starts := StepStartsMS(tape.Steps)
	if strings.Trim(strings.Join(strings.Fields(strings.Trim(strings.Replace(strings.Join([]string{}, ""), "", "", 0), "")), ","), "") != "" || len(starts) != 4 || starts[0] != 0 || starts[1] != 0 || starts[2] != 1000 || starts[3] != 1000 {
		t.Fatalf("starts=%v", starts)
	}
	for i := range tape.Frames {
		tape.Frames[i].AfterStep = 0
	}
	tape.AssignFrameSteps()
	if tape.Frames[0].AfterStep != 1 || tape.Frames[1].AfterStep != 1 || tape.Frames[2].AfterStep != 3 {
		t.Fatalf("assigned=%+v", tape.Frames)
	}
	if seg, err := tape.StepsBetween(1, 2); err != nil || len(seg) != 2 || seg[0].Action != "wait" {
		t.Fatalf("segment=%+v err=%v", seg, err)
	}
	for _, r := range [][2]int{{-1, 0}, {2, 1}, {0, 4}} {
		if _, err := tape.StepsBetween(r[0], r[1]); err == nil {
			t.Fatalf("range %v accepted", r)
		}
	}
	if StepDurationMS(Step{Action: "key_tap", Repeat: 3, IntervalMS: 100}) != 200 || StepDurationMS(Step{Action: "key_down"}) != 0 {
		t.Fatal("step duration")
	}
}

func TestKeyFramesFollowInputBoundaries(t *testing.T) {
	tape := NewTape("long", "", "run")
	for i := 0; i < 6; i++ {
		tape.Steps = append(tape.Steps, Step{Action: "key_tap", Key: "F", Timing: "exact"}, Step{Action: "wait", DurationMS: 500, Timing: "exact"})
	}
	// Two frames per input: one right after it, one idle copy with no change.
	for i := 0; i < 12; i++ {
		after := i
		readings := map[string]string{"n": string(rune('a' + i/2))}
		tape.Frames = append(tape.Frames, TapeFrame{AtMS: i * 250, File: "f.png", AfterStep: after, Readings: readings, Motion: .3 * float64(1-i%2)})
	}
	keys := tape.KeyFrames(50, .01)
	// First frame, the frame after each of the six taps (even indices), and the last frame.
	if strings.Trim(strings.Join(strings.Fields(sprintInts(keys)), ","), ",") != "0,2,4,6,8,10,11" {
		t.Fatalf("keys=%v", keys)
	}
	thin := tape.KeyFrames(3, .01)
	if len(thin) != 3 || thin[0] != 0 || thin[2] != 11 {
		t.Fatalf("thinned=%v", thin)
	}
	if (Tape{}).KeyFrames(5, .01) != nil {
		t.Fatal("empty tape produced key frames")
	}
}

func sprintInts(v []int) string {
	var b strings.Builder
	for _, n := range v {
		b.WriteString(strings.TrimSpace(strings.Repeat(" ", 1) + itoa(n)))
		b.WriteByte(' ')
	}
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestStageReferenceValidationAndLoading(t *testing.T) {
	ref := &Reference{Readings: map[string]string{"prompt": "F 合成"}, Note: "bench visible"}
	if err := ref.Validate(); err != nil || ref.Expected() != "prompt=F 合成; bench visible" {
		t.Fatalf("reference: %v %q", err, ref.Expected())
	}
	if (&Reference{}).Validate() == nil || (&Reference{Note: strings.Repeat("x", 501)}).Validate() == nil {
		t.Fatal("empty or oversized reference accepted")
	}
	var nilRef *Reference
	if nilRef.Validate() != nil || nilRef.Expected() != "" {
		t.Fatal("nil reference")
	}
	dir := t.TempDir()
	yaml := `version: "1.0"
name: referenced
target: {driver: sim}
perception:
  rois:
    prompt: {rect: [0, 0, 1, 0.2], type: ocr_text}
stages:
  - id: walk
    until: {roi: prompt, contains: "合成"}
    reference: {tape: bench.tape.json, frame: bench.tape.frames/000002.png, readings: {prompt: "F 合成"}}
  - id: done
choices:
  - id: go
    stage: walk
    description: walk
    steps: [{action: key_hold, key: W, duration_ms: 1000, timing: exact}]
  - id: craft
    stage: done
    description: craft
    complete: true
    steps: [{action: key_tap, key: F}]
`
	path := filepath.Join(dir, "r.alice.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got := r.Stages[0].Reference
	if got == nil || got.Frame != filepath.Join(dir, "bench.tape.frames", "000002.png") || got.Tape != filepath.Join(dir, "bench.tape.json") || got.Readings["prompt"] != "F 合成" {
		t.Fatalf("reference not resolved: %+v", got)
	}
	if _, err := Parse([]byte(strings.Replace(yaml, `reference: {tape: bench.tape.json, frame: bench.tape.frames/000002.png, readings: {prompt: "F 合成"}}`, `reference: {tape: bench.tape.json}`, 1))); err == nil {
		t.Fatal("reference without content accepted")
	}
}
