package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bettergi"
)

func TestImportBetterGIWritesAValidatedPack(t *testing.T) {
	out := filepath.Join(t.TempDir(), "pack")
	scripts := filepath.Join("..", "..", "pkg", "bettergi", "testdata", "scripts")
	if err := importCommand([]string{"bettergi", "--scripts", scripts, "--out", out}); err != nil {
		t.Fatal(err)
	}
	if _, err := bettergi.Validate(out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, bettergi.ReportFile)); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{nil, {"other"}, {"bettergi", "--out", out}, {"bettergi", "--scripts", scripts}} {
		if err := importCommand(args); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("%v: %v", args, err)
		}
	}
}
