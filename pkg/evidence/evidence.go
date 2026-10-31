// Package evidence stores what one pipeline run observed, so a failure can
// be classified and the data repaired without rerunning the game. A run is
// one directory, created exclusively, never reused:
//
//	<root>/<task>/<run id>/
//	  run.json      the caller's record of the run
//	  events.jsonl  AliceLoop node events and Maa node/recognition/action events, in order
//	  frames/       PNG frames AliceLoop nodes judged (authorizations, blockers)
//	  maa/          Maa's own log directory (maa.log; vision/ when draws are saved)
//	  task.json     Maa's task detail: every node with its recognition and action detail
//
// run.json is runrecipe.Record for a recipe run (whose entry passes nest
// under entries/), agent.RunReport for one pass, the run_entry record in a
// cook; agent.Loop adds spend.json and repair.json (docs/contract.md E1–E3).
// Screenshots may show account information; the root is local and private.
package evidence

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Event is one line of events.jsonl.
type Event struct {
	At     time.Time `json:"at"`
	Kind   string    `json:"kind"`
	Node   string    `json:"node,omitempty"`
	OK     bool      `json:"ok"`
	Detail any       `json:"detail,omitempty"`
	Error  string    `json:"error,omitempty"`
	Frame  string    `json:"frame,omitempty"`
}

// Recorder receives events; a nil Recorder discards them.
type Recorder interface {
	Record(Event)
	SaveFrame(label string, img image.Image) (string, error)
}

// NewRunID is sortable by start time and unique across processes:
// 20261026T224600Z-3f9a1c2e.
func NewRunID(now time.Time) string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return now.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:])
}

// Run is one open run directory.
type Run struct {
	ID, Task, Dir string
	mu            sync.Mutex
	events        *os.File
	frames        int
	err           error
}

// Open creates <root>/<task>/<id>. An existing directory is refused, so a
// previous run's evidence is never overwritten.
func Open(root, task, id string) (*Run, error) {
	if !safeName(task) || !safeName(id) {
		return nil, fmt.Errorf("invalid task or run id")
	}
	parent := filepath.Join(root, task)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return nil, err
	}
	dir := filepath.Join(parent, id)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, err
	}
	for _, sub := range []string{"frames", "maa"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o700); err != nil {
			return nil, err
		}
	}
	f, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &Run{ID: id, Task: task, Dir: dir, events: f}, nil
}

// MaaLogDir is where Maa writes maa.log for this run.
func (r *Run) MaaLogDir() string { return filepath.Join(r.Dir, "maa") }

// Record appends one event. The first write error is kept and returned by
// Close; recording never interrupts the pipeline.
func (r *Run) Record(e Event) {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	b, err := json.Marshal(e)
	if err != nil {
		b, _ = json.Marshal(Event{At: e.At, Kind: e.Kind, Node: e.Node, Error: "unencodable detail: " + err.Error()})
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.events == nil {
		return
	}
	if _, err := r.events.Write(append(b, '\n')); err != nil && r.err == nil {
		r.err = err
	}
}

// SaveFrame writes a numbered PNG and returns its path relative to the run.
func (r *Run) SaveFrame(label string, img image.Image) (string, error) {
	r.mu.Lock()
	r.frames++
	n := r.frames
	r.mu.Unlock()
	name := fmt.Sprintf("%04d-%s.png", n, sanitize(label))
	f, err := os.OpenFile(filepath.Join(r.Dir, "frames", name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	err = png.Encode(f, img)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return filepath.ToSlash(filepath.Join("frames", name)), err
}

// WriteJSON writes one indented JSON file in the run directory.
func (r *Run) WriteJSON(name string, v any) error {
	if !safeName(strings.TrimSuffix(name, ".json")) {
		return fmt.Errorf("invalid evidence file name %q", name)
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.Dir, name), append(b, '\n'), 0o600)
}

// Close flushes events and reports the first write failure.
func (r *Run) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.events == nil {
		return r.err
	}
	err := r.events.Close()
	r.events = nil
	return errors.Join(r.err, err)
}

func safeName(s string) bool {
	if s == "" || len(s) > 128 || s == "." || s == ".." {
		return false
	}
	return sanitize(s) == s
}

func sanitize(s string) string {
	out := []rune{}
	for _, c := range s {
		if c == '-' || c == '_' || c == '.' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			out = append(out, c)
		} else {
			out = append(out, '_')
		}
	}
	if len(out) > 64 {
		out = out[:64]
	}
	return string(out)
}
