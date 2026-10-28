package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestSelftestChecksTheExamples(t *testing.T) {
	dirs, _ := filepath.Glob(filepath.Join("..", "..", "examples", "*_bundle"))
	if len(dirs) != 2 {
		t.Fatalf("example directories: %v", dirs)
	}
	var out strings.Builder
	if err := selftest(context.Background(), &out, dirs); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if strings.Count(out.String(), "PASS") != 4 {
		t.Fatalf("output:\n%s", out.String())
	}
	if err := selftest(context.Background(), &out, []string{t.TempDir()}); err == nil {
		t.Fatal("a directory without a manifest passed")
	}
}
