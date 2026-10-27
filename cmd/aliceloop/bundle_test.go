package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bundle"
	"github.com/portwatcher/aliceloop/pkg/config"
)

func TestBundleCheckLoadsAVerifiedBundle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "menu_chain")
	if err := bundle.MenuChain().Write(dir); err != nil {
		t.Fatal(err)
	}
	if err := bundleCommand(context.Background(), []string{"check", dir}, config.Config{}); err != nil {
		t.Fatal(err)
	}
	err := bundleCommand(context.Background(), []string{"run", dir}, config.Config{})
	if err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("run without a target: %v", err)
	}
}

func TestBundleGenerateRegeneratesAnEditedManifest(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "menu_chain")
	if err := bundle.MenuChain().Write(dir); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, bundle.ManifestFile)
	raw, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), `"^秘境门前$"`, `"^秘境门前.*$"`, 1)
	if edited == string(raw) {
		t.Fatal("fixture label not found")
	}
	if err := os.WriteFile(manifest, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := bundle.Load(dir); err == nil {
		t.Fatal("a stale pipeline was accepted")
	}
	if err := bundleCommand(context.Background(), []string{"generate", dir}, config.Config{}); err != nil {
		t.Fatal(err)
	}
	if _, err := bundle.Load(dir); err != nil {
		t.Fatalf("regenerated bundle: %v", err)
	}
	if err := os.WriteFile(manifest, []byte(strings.Replace(edited, `"entry"`, `"entry_node"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := bundleCommand(context.Background(), []string{"generate", dir}, config.Config{}); err == nil {
		t.Fatal("an unknown manifest field was accepted")
	}
}

// --entry NAME[:TIMEOUT] repeats into a sequence; the console adapter's
// --controller-url is gone.
func TestBundleRunEntriesFormASequence(t *testing.T) {
	var f entryFlag
	for _, v := range []string{"Domain:150s", "DomainDoor"} {
		if err := f.Set(v); err != nil {
			t.Fatal(err)
		}
	}
	if len(f) != 2 || f[0].Name != "Domain" || f[0].Timeout != 150*time.Second || f[1].Name != "DomainDoor" || f[1].Timeout != 0 || f.String() != "Domain,DomainDoor" {
		t.Fatalf("entries %+v", f)
	}
	for _, v := range []string{"", ":10s", "Domain:soon", "Domain:-1s", "Domain:0"} {
		if err := f.Set(v); err == nil {
			t.Errorf("accepted %q", v)
		}
	}
	dir := filepath.Join(t.TempDir(), "menu_chain")
	if err := bundle.MenuChain().Write(dir); err != nil {
		t.Fatal(err)
	}
	err := bundleCommand(context.Background(), []string{"run", dir, "--window", "Game", "--controller-url", "http://127.0.0.1:7788"}, config.Config{})
	if err == nil || !strings.Contains(err.Error(), "controller-url") {
		t.Fatalf("controller-url: %v", err)
	}
}

func TestBundleRunRefusesAnUnknownEntry(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "menu_chain")
	if err := bundle.MenuChain().Write(dir); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--entry", "NoSuchNode"},
		{"--entry", "Start:30s", "--entry", "NoSuchNode:5s"},
	} {
		err := bundleCommand(context.Background(), append([]string{"run", dir, "--window", "Game"}, args...), config.Config{})
		if err == nil || !strings.Contains(err.Error(), "NoSuchNode") {
			t.Fatalf("unknown entry %v: %v", args, err)
		}
	}
}

// The live-verified ZZZ bundle stays loadable: valid references and a
// pipeline regenerated from its manifest.
func TestZZZDailyBundleLoads(t *testing.T) {
	l, err := bundle.Load(filepath.Join("..", "..", "examples", "zzz_daily_bundle"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{"Observe", "Handbook", "Coffee"} {
		if !slices.ContainsFunc(l.Nodes, func(n bundle.Node) bool { return n.Name == entry }) {
			t.Errorf("entry %s is missing", entry)
		}
	}
}
