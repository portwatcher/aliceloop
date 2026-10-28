package maaext

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

// TestProbeJudgesAFrameWithoutInput runs recipe recognition nodes and the
// screen catalog on one fresh frame through a task defined only in its
// override, and hands a run-level blocker to the resolver chain. Maa's
// RunRecognition ignores a node's inverse, so the probe applies it, also
// over an Or (the Genshin manifest's Rs.Spent relies on it).
func TestProbeJudgesAFrameWithoutInput(t *testing.T) {
	run, err := evidence.Open(t.TempDir(), "probe", evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close()
	rt := testRuntime(t, run.MaaLogDir())
	menu := sim.GenshinMenu()
	menu.Face = cjkFace(t, 20)
	b := recipe.MenuChain()
	ocr := func(label string) recipe.Recognition {
		return recipe.Recognition{Type: recipe.OCR, OCR: &recipe.OCRParams{Expected: []string{label}}}
	}
	b.Nodes = append(b.Nodes,
		recipe.Node{Name: "Not.Main", Recognition: ocr("^派蒙菜单$"), Action: recipe.Action{Type: recipe.DoNothing}, Inverse: true},
		recipe.Node{Name: "Not.Character", Recognition: recipe.Recognition{Type: recipe.Or, AnyOf: []string{"Sig.Character", "Sig.Source"}},
			Action: recipe.Action{Type: recipe.DoNothing}, Inverse: true})
	dir := filepath.Join(t.TempDir(), "recipe")
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := recipe.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	components := &Components{Catalog: loaded.Catalog(), Navigation: loaded, Resolvers: resolver.Chain{Last: resolver.Stop{}}}
	s, err := Open(SessionOptions{Runtime: rt, Resources: []string{dir}, Custom: &DriverController{Driver: menu, Ctx: ctx}, Components: components, Recorder: run})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	nodes := []ProbeNode{{Name: "Sig.Main"}, {Name: "Sig.Character"}, {Name: "Not.Main", Inverse: true}, {Name: "Not.Character", Inverse: true}}
	got, err := s.Probe(ctx, nodes, true)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"Sig.Main": true, "Sig.Character": false, "Not.Main": false, "Not.Character": true}
	for name, hit := range want {
		if got.Hits[name] != hit {
			t.Errorf("%s hit %v, want %v (all %v)", name, got.Hits[name], hit, got.Hits)
		}
	}
	if got.Screen != "main" {
		t.Errorf("screen %q", got.Screen)
	}
	if _, err := s.Probe(ctx, []ProbeNode{{Name: "Nowhere"}}, false); err == nil {
		t.Error("an undefined node was probed")
	}
	if err := s.Block(ctx, "start_screen", "test blocker"); err == nil {
		t.Error("the stop resolver resolved a blocker")
	}
	if visits, taps := menu.Visits(); taps != 0 || len(visits) != 1 {
		t.Fatalf("probe sent input: visits %v, taps %d", visits, taps)
	}
	if kinds := eventKinds(t, run.Dir); kinds["probe:ok"] != 1 || kinds["probe:fail"] != 1 || kinds["AliceResolve:fail"] == 0 {
		t.Fatalf("events %v", kinds)
	}
}
