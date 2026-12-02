package recipe

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/fight"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/state"
)

func fromJSON[T any](t *testing.T, js string) T {
	t.Helper()
	var v T
	dec := json.NewDecoder(strings.NewReader(js))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// withCombat is the menu chain with a state, a combat block over it and
// a node that fights by the block.
func withCombat(t *testing.T) Recipe {
	b := MenuChain()
	st := fromJSON[state.Spec](t, `{
	  "readings": [
	    {"name": "tbar", "node": "Lbl.Notice", "kind": "presence"},
	    {"name": "thp", "node": "Lbl.Confirm", "kind": "text"}],
	  "fields": [
	    {"name": "target.present", "type": "bool", "from": "tbar"},
	    {"name": "target.hp", "type": "gauge", "from": "thp", "estimate": {"hold_ms": 1500}}]}`)
	cb := fromJSON[fight.Spec](t, `{
	  "roles": {"target.present": {"field": "target.present", "is": true}},
	  "numbers": {"target.hp": "target.hp"},
	  "acquire": {"kind": "on_attack"}, "face": "auto", "approach": {"kind": "auto"},
	  "rotation": {"kind": "hold", "key": "F10"},
	  "move": {"forward": "W"}, "camera": {}}`)
	b.State, b.Combat = &st, &cb
	b.Nodes = append(b.Nodes, Node{Name: "Fight", Recognition: Recognition{Type: DirectHit},
		Action: Action{Type: node.Combat, Fight: &fight.Params{TimeoutMS: 120000}}})
	return b
}

// AliceCombat with a fight block fights by the recipe's combat block: the
// node carries only its own limits, and the pipeline hands them over
// under "fight".
func TestFightNodeValidatesAndGenerates(t *testing.T) {
	b := withCombat(t)
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	raw, err := b.MaaPipeline()
	if err != nil {
		t.Fatal(err)
	}
	var pl map[string]map[string]any
	if err := json.Unmarshal(raw, &pl); err != nil {
		t.Fatal(err)
	}
	act, _ := pl["Fight"]["action"].(map[string]any)
	param, _ := act["param"].(map[string]any)
	own, _ := param["custom_action_param"].(map[string]any)
	limits, _ := own["fight"].(map[string]any)
	if act["type"] != "Custom" || param["custom_action"] != node.Combat || limits["timeout_ms"] != float64(120000) {
		t.Fatalf("%v", act)
	}
}

func TestFightNodeNeedsItsBlocks(t *testing.T) {
	last := func(b *Recipe) *Action { return &b.Nodes[len(b.Nodes)-1].Action }
	for name, tc := range map[string]struct {
		edit func(*Recipe)
		want string
	}{
		"no combat block":          {func(b *Recipe) { b.Combat = nil }, "combat and state blocks"},
		"no state block":           {func(b *Recipe) { b.State = nil }, "declare a state block"},
		"both blocks on the node":  {func(b *Recipe) { last(b).Combat = fightParams() }, "unexpected combat parameters"},
		"no time limit":            {func(b *Recipe) { last(b).Fight.TimeoutMS = 0 }, "timeout_ms"},
		"a key the platform lacks": {func(b *Recipe) { b.Combat.Rotation.Key = "F99" }, "F99"},
		"a role on an undeclared field": {func(b *Recipe) {
			b.Combat.Roles[fight.RoleWanted] = fromJSON[state.Cond](t, `{"field": "target.kind", "eq": "enemy"}`)
		}, "target.kind"},
		"a fight's own role on an undeclared field": {func(b *Recipe) {
			last(b).Fight.Roles = map[string]state.Cond{fight.RoleWanted: fromJSON[state.Cond](t, `{"field": "target.boss", "eq": "yes"}`)}
		}, "target.boss"},
	} {
		b := withCombat(t)
		tc.edit(&b)
		if err := b.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want one naming %q", name, err, tc.want)
		}
	}
}
