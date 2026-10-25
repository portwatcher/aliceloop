package recipe

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// Tape is a recording kept as reference: what a human or an earlier run did
// once, and what the screen showed while they did it. The engine never
// replays a tape as a whole. The planner compiles it into stages whose
// checkpoints are observed, and the recorded inputs between checkpoints
// become ordinary steps. A tape without frames cannot yield checkpoints.
type Tape struct {
	Version    string `json:"version"`
	Name       string `json:"name"`
	Anchor     string `json:"anchor,omitempty"`
	Source     string `json:"source"`
	RecordedAt string `json:"recorded_at"`
	Window     string `json:"window,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	// Events is the raw human input timeline; Steps is the exact-timing form
	// the compiler slices into segments.
	Events []bridge.InputEvent `json:"events,omitempty"`
	Steps  []Step              `json:"steps"`
	Frames []TapeFrame         `json:"frames"`
}

// TapeFrame is one captured screen with the readings the recipe's ROIs gave
// at that moment. AfterStep is the index of the last step that had started
// when the frame was captured, or -1 before the first input. Motion is the
// change from the previous frame of the tape.
type TapeFrame struct {
	AtMS      int               `json:"at_ms"`
	File      string            `json:"file"`
	AfterStep int               `json:"after_step"`
	Readings  map[string]string `json:"readings,omitempty"`
	Motion    float64           `json:"motion,omitempty"`
}

const (
	TapeVersion   = "1.0"
	maxTapeSteps  = 4096
	maxTapeFrames = 20000
)

func NewTape(name, anchor, source string) Tape {
	return Tape{Version: TapeVersion, Name: name, Anchor: anchor, Source: source, RecordedAt: time.Now().UTC().Format(time.RFC3339)}
}

// FramesDir is the directory beside a tape file that holds its PNG frames.
func FramesDir(tapePath string) string {
	return strings.TrimSuffix(tapePath, filepath.Ext(tapePath)) + ".frames"
}

// ValidateTapeSteps rejects inputs a recording cannot contain. Observation
// waits and text lookups belong to the compiled recipe, not to the tape.
func ValidateTapeSteps(steps []Step) error {
	if len(steps) > maxTapeSteps {
		return fmt.Errorf("tape exceeds %d steps", maxTapeSteps)
	}
	for i, s := range steps {
		switch s.Action {
		case "wait_until", "tap_text", "tap_ocr_text", "text":
			return fmt.Errorf("tape step %d: %s is not a recordable input", i, s.Action)
		}
		if err := s.Validate(); err != nil {
			return fmt.Errorf("tape step %d: %w", i, err)
		}
	}
	return nil
}

func (t Tape) Validate() error {
	if t.Version != TapeVersion {
		return fmt.Errorf("unsupported tape version %q (expected %s)", t.Version, TapeVersion)
	}
	if t.Name == "" || len(t.Name) > 128 {
		return fmt.Errorf("tape name must contain 1–128 characters")
	}
	if err := ValidateTapeSteps(t.Steps); err != nil {
		return err
	}
	if len(t.Steps) == 0 && len(t.Frames) == 0 {
		return fmt.Errorf("tape is empty")
	}
	if len(t.Frames) > maxTapeFrames {
		return fmt.Errorf("tape exceeds %d frames", maxTapeFrames)
	}
	for i, f := range t.Frames {
		if f.AtMS < 0 || (i > 0 && f.AtMS < t.Frames[i-1].AtMS) {
			return fmt.Errorf("tape frame %d is out of order", i)
		}
		if f.File == "" || filepath.IsAbs(f.File) || strings.Contains(f.File, "..") {
			return fmt.Errorf("tape frame %d needs a relative file inside the frames directory", i)
		}
		if f.AfterStep < -1 || f.AfterStep >= len(t.Steps) {
			return fmt.Errorf("tape frame %d refers to step %d", i, f.AfterStep)
		}
	}
	return nil
}

func LoadTape(path string) (Tape, error) {
	var t Tape
	b, err := os.ReadFile(path)
	if err != nil {
		return t, err
	}
	if err = json.Unmarshal(b, &t); err != nil {
		return t, fmt.Errorf("decode tape %s: %w", path, err)
	}
	if err = t.Validate(); err != nil {
		return t, fmt.Errorf("tape %s: %w", path, err)
	}
	return t, nil
}

func SaveTape(path string, t Tape) error {
	if err := t.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWrite(path, b)
}

// StepDurationMS is how long a step occupies the timeline when executed.
func StepDurationMS(s Step) int {
	switch s.Action {
	case "wait", "key_hold", "mouse_hold", "swipe", "mouse_move_rel":
		return s.DurationMS
	case "key_tap", "mouse_click", "tap_text", "tap_ocr_text":
		n := s.Repeat
		if n < 1 {
			n = 1
		}
		return (n - 1) * s.IntervalMS
	case "wheel":
		n := s.DY
		if n < 0 {
			n = -n
		}
		if n < 1 {
			n = 1
		}
		return (n - 1) * s.IntervalMS
	}
	return 0
}

// StepStartsMS returns each step's start time on the tape timeline.
func StepStartsMS(steps []Step) []int {
	starts := make([]int, len(steps))
	at := 0
	for i, s := range steps {
		starts[i] = at
		at += StepDurationMS(s)
	}
	return starts
}

// AssignFrameSteps sets each frame's AfterStep from its timestamp, for
// recordings whose steps were compiled after the frames were captured.
func (t *Tape) AssignFrameSteps() {
	starts := StepStartsMS(t.Steps)
	for i := range t.Frames {
		after := -1
		for j, start := range starts {
			if start <= t.Frames[i].AtMS {
				after = j
			}
		}
		t.Frames[i].AfterStep = after
	}
}

// StepsBetween returns the recorded steps of an inclusive index range.
func (t Tape) StepsBetween(from, to int) ([]Step, error) {
	if from < 0 || to < from || to >= len(t.Steps) {
		return nil, fmt.Errorf("tape has steps 0–%d; range %d–%d is invalid", len(t.Steps)-1, from, to)
	}
	return append([]Step(nil), t.Steps[from:to+1]...), nil
}

// KeyFrames selects the frames that best show the tape's state changes: the
// first frame, the first frame after each input (a step that is not a wait),
// and the last frame. Frames whose readings match the previously kept frame
// and whose change from their predecessor is below minMotion are dropped;
// the rest is thinned evenly to at most max, keeping the first and the last.
func (t Tape) KeyFrames(max int, minMotion float64) []int {
	if len(t.Frames) == 0 || max < 1 {
		return nil
	}
	wanted := map[int]bool{0: true, len(t.Frames) - 1: true}
	next := 0
	for i, s := range t.Steps {
		if s.Action == "wait" {
			continue
		}
		for next < len(t.Frames) && t.Frames[next].AfterStep < i {
			next++
		}
		if next < len(t.Frames) {
			wanted[next] = true
		}
	}
	var kept []int
	for i := range t.Frames {
		if !wanted[i] {
			continue
		}
		if len(kept) > 0 && i != len(t.Frames)-1 && t.Frames[i].Motion < minMotion && sameReadings(t.Frames[kept[len(kept)-1]].Readings, t.Frames[i].Readings) {
			continue
		}
		kept = append(kept, i)
	}
	if len(kept) <= max {
		return kept
	}
	thinned := make([]int, 0, max)
	for k := 0; k < max; k++ {
		thinned = append(thinned, kept[k*(len(kept)-1)/(max-1)])
	}
	return thinned
}

func sameReadings(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if strings.TrimSpace(b[k]) != strings.TrimSpace(v) {
			return false
		}
	}
	return true
}
