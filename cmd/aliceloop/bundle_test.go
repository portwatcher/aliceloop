package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/agent"
	"github.com/portwatcher/aliceloop/pkg/bundle"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/maaext"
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

func TestBundleQueueParsesRequests(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "menu_chain")
	if err := bundle.MenuChain().Write(dir); err != nil {
		t.Fatal(err)
	}
	l, err := bundle.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	req, entries, err := parseQueueRequest([]byte(`{"entries": ["Start:150s", "Done"], "stop_on_blocker": true}`))
	if err != nil || !req.StopOnBlocker || req.StopApp || req.Quit || len(entries) != 2 {
		t.Fatalf("good request: %+v %+v %v", req, entries, err)
	}
	if total, err := checkEntries(l, entries, time.Minute); err != nil || total != 150*time.Second+time.Minute || entries[1].Timeout != time.Minute {
		t.Fatalf("checked %+v total %v: %v", entries, total, err)
	}
	if _, entries, err = parseQueueRequest([]byte(`{"entries": ["NoSuchNode"]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := checkEntries(l, entries, time.Minute); err == nil || !strings.Contains(err.Error(), "NoSuchNode") {
		t.Fatalf("unknown entry: %v", err)
	}
	for _, raw := range []string{`{"entries": ["Start:soon"]}`, `{"entries": ["Start:0"]}`, `{"entry": ["Start"]}`, `{}`, `not json`} {
		if _, _, err := parseQueueRequest([]byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, raw := range []string{`{"stop_app": true}`, `{"quit": true}`} {
		req, entries, err := parseQueueRequest([]byte(raw))
		if err != nil || len(entries) != 0 || req.StopApp == req.Quit {
			t.Errorf("%s: %+v %v", raw, req, err)
		}
	}
}

// A request runs once: its result is written next to it, the request file
// is deleted, and a request whose result already exists is skipped.
func TestBundleQueueRunsEachRequestOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "menu_chain")
	if err := bundle.MenuChain().Write(dir); err != nil {
		t.Fatal(err)
	}
	qdir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(qdir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("01-good.json", `{"entries": ["Start:30s"]}`)
	write("02-unknown.json", `{"entries": ["Start", "NoSuchNode"]}`)
	write("03-bad.json", `{"entries": ["Start:soon"]}`)
	write("04-old.json", `{"entries": ["Start"]}`)
	write("04-old.result.json", `{}`)
	write("05-quit.json", `{"quit": true}`)
	write("06-later.json", `{"entries": ["Done"]}`)
	write("notes.txt", `ignored`)
	var runs [][]maaext.Entry
	var stops int
	q := &bundleQueue{Dir: qdir, Timeout: time.Minute, Out: io.Discard, Poll: time.Millisecond,
		Load: func() (*bundle.Loaded, error) { return bundle.Load(dir) },
		Run: func(_ context.Context, _ *bundle.Loaded, entries []maaext.Entry, _ bool) ([]agent.RunReport, error) {
			runs = append(runs, entries)
			return []agent.RunReport{{RunID: "r", Success: entries[0].Name != "Done", FailedNode: "Done"}}, nil
		},
		StopApp: func(context.Context) error { stops++; return nil },
	}
	if err := q.Serve(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0][0].Name != "Start" || runs[0][0].Timeout != 30*time.Second || stops != 0 {
		t.Fatalf("runs %+v stops %d", runs, stops)
	}
	read := func(name string) queueResult {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(qdir, name))
		if err != nil {
			t.Fatal(err)
		}
		var res queueResult
		if err := json.Unmarshal(raw, &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := read("01-good.result.json"); res.Error != "" || len(res.Reports) != 1 || res.Started == "" || res.Ended == "" || res.Request.Entries[0] != "Start:30s" {
		t.Fatalf("good result %+v", res)
	}
	if res := read("02-unknown.result.json"); !strings.Contains(res.Error, "NoSuchNode") || len(res.Reports) != 0 {
		t.Fatalf("unknown result %+v", res)
	}
	if res := read("03-bad.result.json"); !strings.Contains(res.Error, "soon") {
		t.Fatalf("bad result %+v", res)
	}
	if res := read("04-old.result.json"); res.Started != "" {
		t.Fatalf("old result rewritten: %+v", res)
	}
	read("05-quit.result.json")
	for name, want := range map[string]bool{"01-good.json": false, "02-unknown.json": false, "05-quit.json": false, "04-old.json": true, "06-later.json": true, "notes.txt": true} {
		if _, err := os.Stat(filepath.Join(qdir, name)); (err == nil) != want {
			t.Errorf("%s present=%v", name, err == nil)
		}
	}
	// Restarted: the old request is still skipped; the failed sequence is
	// a normal result; stop_app stops the game and ends the queue.
	write("07-stop.json", `{"entries": ["Start"], "stop_app": true}`)
	runs = nil
	if err := q.Serve(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 || runs[0][0].Name != "Done" || runs[1][0].Timeout != time.Minute || stops != 1 {
		t.Fatalf("runs %+v stops %d", runs, stops)
	}
	if res := read("06-later.result.json"); !strings.Contains(res.Error, "run failed at Done") {
		t.Fatalf("failed sequence result %+v", res)
	}
	// An unrecoverable controller error ends the queue with the error.
	write("08-lost.json", `{"entries": ["Start"]}`)
	q.Run = func(context.Context, *bundle.Loaded, []maaext.Entry, bool) ([]agent.RunReport, error) {
		return nil, controllerError{errors.New("connect: denied")}
	}
	if err := q.Serve(context.Background()); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("lost controller: %v", err)
	}
	if res := read("08-lost.result.json"); !strings.Contains(res.Error, "denied") {
		t.Fatalf("lost result %+v", res)
	}
}
