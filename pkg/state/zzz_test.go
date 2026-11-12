package state_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/state"
)

// The second game's state is data only (docs/state-design.md §11): the ZZZ
// daily's catalog becomes the screen field and its battery a number, with
// no engine change for the game.
func TestZZZDeclaresItsStateAsData(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "examples", "zzz_daily", "recipe.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Screens []struct{ Name, Signature string } `json:"screens"`
		State   state.Spec                           `json:"state"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if err := r.State.Validate(nil); err != nil {
		t.Fatal(err)
	}
	s := state.NewStore(r.State)
	at := time.Unix(100, 0)
	frame := func(sig, battery string) {
		obs := fake{}
		if sig != "" {
			obs[sig] = node.Observation{Hit: true}
		}
		obs["Read.Battery"] = node.Observation{Hit: true, Boxes: []node.Box{{Text: battery}}}
		at = at.Add(1100 * time.Millisecond)
		s.Update(at, uint64(at.UnixNano()), obs)
	}
	city := ""
	for _, sc := range r.Screens {
		if sc.Name == "city" {
			city = sc.Signature
		}
	}
	frame(city, "120")
	frame(city, "120")
	v := s.Values(at)
	if v["ui.screen"] != "city" || v["res.battery"] != "120" {
		t.Fatalf("%v", v)
	}
	frame("", "120")
	if got := s.Values(at)["ui.screen"]; got != "unknown" {
		t.Fatalf("no signature: %q", got)
	}
}
