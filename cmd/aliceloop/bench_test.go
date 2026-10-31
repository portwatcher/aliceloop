package main

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bench"
	"github.com/portwatcher/aliceloop/pkg/config"
)

func TestParseBench(t *testing.T) {
	f, err := parseBench([]string{"--scenario", "baseline", "--scenario", "popup-0.3", "--seeds", "5", "--baseline", "b.json"})
	if err != nil || f.suite != bench.SuiteRun || len(f.scenarios) != 2 || f.seeds != 5 || f.tolerance != 0.1 || f.baseline != "b.json" {
		t.Fatalf("%+v %v", f, err)
	}
	if f, err := parseBench([]string{"--suite", "cook", "--provider", "work", "--budget-usd", "3"}); err != nil || f.budget != 3 {
		t.Fatalf("cook: %+v %v", f, err)
	}
	for _, bad := range [][]string{
		{"--suite", "cook"},                       // a paid model needs both
		{"--suite", "cook", "--provider", "work"}, // and a ceiling
		{"--provider", "work"},                    // only the cook suite calls a model
		{"--suite", "replay"},
		{"--seeds", "-1"},
		{"--tolerance", "2"},
		{"extra"},
	} {
		if _, err := parseBench(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// A machine without the Maa runtime exits 2, not 1: nothing was measured.
func TestBenchWithoutTheRuntimeExitsTwo(t *testing.T) {
	c := config.Config{RuntimeDir: t.TempDir()}
	err := benchCommand(context.Background(), []string{"--file", filepath.Join("..", "..", bench.SuiteFile), "--out", t.TempDir()}, c, io.Discard)
	var code exitCode
	if !errors.As(err, &code) || code.code != 2 || !errors.Is(err, bench.ErrPrerequisite) || !strings.Contains(err.Error(), "runtime") {
		t.Fatalf("err %v", err)
	}
	if err := benchCommand(context.Background(), []string{"--file", "nonesuch.json"}, c, io.Discard); err == nil || !strings.Contains(err.Error(), "--file") {
		t.Fatalf("missing suite: %v", err)
	}
}
