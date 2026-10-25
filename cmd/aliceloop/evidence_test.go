package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/config"
)

func TestRunEvidencePreservesObservedFramesAndRefusesOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "observe.yaml")
	content := `version: "1.0"
name: evidence
target: {driver: sim}
perception: {tick_interval_ms: 1}
tasks: [sample]
choices:
  - id: sample
    description: Observe once.
    steps: [{action: wait, duration_ms: 1}]
`
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	evidence := filepath.Join(dir, "evidence")
	if err := run(context.Background(), []string{path, "--evidence-dir", evidence, "--no-recovery", "--max-ticks", "2"}, config.Config{}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(evidence, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var finished bool
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var item struct {
			Kind       string `json:"kind"`
			Screenshot string `json:"screenshot"`
		}
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			t.Fatal(err)
		}
		if item.Screenshot != "" {
			if _, err := os.Stat(filepath.Join(evidence, item.Screenshot)); err != nil {
				t.Fatal(err)
			}
		}
		if item.Kind == "finished" {
			finished = item.Screenshot != ""
		}
	}
	if !finished {
		t.Fatalf("missing final screenshot: %s", b)
	}
	if _, err := openEvidence(evidence); err == nil {
		t.Fatal("overwrote prior evidence")
	}
}
