package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/portwatcher/aliceloop/pkg/loop"
)

// Evidence is explicit and local: screenshots may include account information.
// Each invocation gets a fresh directory, so an interrupted run is preserved.
type evidenceWriter struct {
	dir      string
	file     *os.File
	sequence int
}

func openEvidence(dir string) (*evidenceWriter, error) {
	if dir == "" {
		return nil, nil
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, fmt.Errorf("create new evidence directory: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	return &evidenceWriter{dir: dir, file: f}, nil
}

func (w *evidenceWriter) write(e loop.Event) error {
	if w == nil {
		return nil
	}
	w.sequence++
	frame := ""
	if len(e.Frame) > 0 {
		frame = fmt.Sprintf("%06d-%s.png", w.sequence, e.Kind)
		if err := os.WriteFile(filepath.Join(w.dir, frame), e.Frame, 0600); err != nil {
			return err
		}
	}
	if err := json.NewEncoder(w.file).Encode(struct {
		loop.Event
		Screenshot string `json:"screenshot,omitempty"`
	}{e, frame}); err != nil {
		return err
	}
	return w.file.Sync()
}

func (w *evidenceWriter) close() error {
	if w == nil {
		return nil
	}
	return w.file.Close()
}
