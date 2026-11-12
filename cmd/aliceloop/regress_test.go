package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepeatedRepairsWarnsOnTheThirdPatchOfOneTarget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "repairs.jsonl")
	write := func(lines ...string) {
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"target": "target.kind"}`, `{"target": "target.kind"}`)
	if w := repeatedRepairs(path, 3); w != "" {
		t.Fatalf("two: %q", w)
	}
	write(`{"target": "task.verb"}`, `{"target": "target.kind"}`, `{"target": "target.kind"}`, `{"target": "target.kind"}`)
	if w := repeatedRepairs(path, 3); !strings.Contains(w, "target.kind") {
		t.Fatalf("three: %q", w)
	}
	if w := repeatedRepairs(filepath.Join(t.TempDir(), "none.jsonl"), 3); w != "" {
		t.Fatalf("no file: %q", w)
	}
}
