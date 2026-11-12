package maaext

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
	"github.com/portwatcher/aliceloop/pkg/state"
)

// AliceState through Maa on the simulator's menu: the frame being judged
// updates the state from the recipe's readings, the condition is judged on
// it, and the evidence gets the frame's readings and a snapshot.
func TestAliceStateJudgesTheEstimatedState(t *testing.T) {
	run, err := evidence.Open(t.TempDir(), "state", evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close()
	rt := testRuntime(t, run.MaaLogDir())
	menu := sim.GenshinMenu()
	menu.Face = cjkFace(t, 20)
	b := recipe.MenuChain()
	var spec state.Spec
	if err := json.Unmarshal([]byte(`{
	  "readings": [{"name": "main", "node": "Sig.Main", "kind": "presence"}, {"name": "title", "node": "St.Title", "kind": "text"}],
	  "fields": [
	    {"name": "ui.page", "type": "enum", "default": "other", "cases": [{"value": "main", "when": {"reading": "main", "is": true}}]},
	    {"name": "ui.title", "type": "text", "from": "title"}]}`), &spec); err != nil {
		t.Fatal(err)
	}
	b.State = &spec
	eq := func(field, v string) *state.Params { return &state.Params{When: state.Cond{Field: field, Eq: &v}} }
	b.Nodes = append(b.Nodes,
		recipe.Node{Name: "St.Title", Recognition: recipe.Recognition{Type: recipe.OCR, ROI: &[4]int{0, 0, 300, 60}, OCR: &recipe.OCRParams{}}, Action: recipe.Action{Type: recipe.DoNothing}},
		recipe.Node{Name: "Is.Main", Recognition: recipe.Recognition{Type: node.State, State: eq("ui.page", "main")}, Action: recipe.Action{Type: recipe.DoNothing}},
		recipe.Node{Name: "Is.Other", Recognition: recipe.Recognition{Type: node.State, State: eq("ui.page", "other")}, Action: recipe.Action{Type: recipe.DoNothing}})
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
	components := &Components{Catalog: loaded.Catalog(), Navigation: loaded, Resolvers: resolver.Chain{Last: resolver.Stop{}}, State: state.NewStore(*loaded.State)}
	s, err := Open(SessionOptions{Runtime: rt, Resources: []string{dir}, Custom: &DriverController{Driver: menu, Ctx: ctx}, Components: components, Recorder: run})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Probe(ctx, []ProbeNode{{Name: "Is.Main"}, {Name: "Is.Other"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Hits["Is.Main"] || got.Hits["Is.Other"] {
		t.Fatalf("hits %v, state %v", got.Hits, components.State.Values(time.Now()))
	}
	if title := components.State.Values(time.Now())["ui.title"]; title != "派蒙菜单" {
		t.Errorf("title %q", title)
	}
	if kinds := eventKinds(t, run.Dir); kinds["state.frame:ok"] != 1 || kinds["state.snapshot:ok"] != 1 || kinds["AliceState:ok"] != 1 || kinds["AliceState:fail"] != 1 {
		t.Fatalf("events %v", kinds)
	}
}
