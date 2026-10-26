package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/planner"
)

func TestAssumptionsSidecarAndListing(t *testing.T) {
	if got := assumptionsPath(filepath.Join("out", "daily.alice.yaml")); got != filepath.Join("out", "daily.alice.assumptions.json") {
		t.Fatalf("sidecar path %s", got)
	}
	assumptions := []planner.Assumption{{Assumption: "Diona holds E for 1.5 s.", Basis: planner.BasisWebSearch, Source: "wiki.example.test", Reason: "Shield step.", Verify: "Hold E and watch the shield."}}
	out := formatAssumptions(assumptions, "daily.alice.assumptions.json")
	if !strings.Contains(out, "Planner assumptions (1, written to daily.alice.assumptions.json):\n  - [web_search, wiki.example.test] Diona holds E for 1.5 s.\n        verify: Hold E and watch the shield.\n") {
		t.Fatalf("unexpected layout:\n%s", out)
	}
	if out = formatAssumptions(nil, "x"); out != "Planner assumptions: none\n" {
		t.Fatalf("empty layout: %q", out)
	}
	path := filepath.Join(t.TempDir(), "a.assumptions.json")
	for _, list := range [][]planner.Assumption{assumptions, nil} {
		if err := writeAssumptions(path, list); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(path)
		var read []planner.Assumption
		if err := json.Unmarshal(data, &read); err != nil || len(read) != len(list) || read == nil {
			t.Fatalf("sidecar %s: %v", data, err)
		}
	}
}

func TestLoadAttachmentsReferencesRelativeToRecipe(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "assets", "genshin")
	if err := os.MkdirAll(filepath.Join(dir, "templates"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "templates", "bench.png"), []byte("png"), 0o644)
	os.WriteFile(filepath.Join(dir, planner.ManifestFile), []byte(`{"attachments":[{"name":"bench","kind":"template","path":"templates/bench.png","description":"Bench icon.","coverage":"Teyvat"}]}`), 0o644)
	a, err := loadAttachments(dir, filepath.Join(root, "recipes", "daily.alice.yaml"))
	if err != nil || a.Ref != "../assets/genshin" {
		t.Fatalf("ref=%q err=%v", a.Ref, err)
	}
	if !strings.Contains(a.Manifest(), "ref: ../assets/genshin/templates/bench.png") {
		t.Fatalf("manifest: %s", a.Manifest())
	}
	if _, err = loadAttachments(filepath.Join(root, "missing"), "daily.alice.yaml"); err == nil {
		t.Fatal("missing attachment directory accepted")
	}
}
