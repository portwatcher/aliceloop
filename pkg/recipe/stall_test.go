package recipe

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/state"
)

// stateLoop is MenuChain with a state that declares progress and a loop
// that decides on it.
func stateLoop(t *testing.T, progress bool) Recipe {
	t.Helper()
	r := MenuChain()
	r.Nodes = append(r.Nodes, Node{Name: "St.Dist", Recognition: Recognition{Type: OCR, OCR: &OCRParams{}}, Action: Action{Type: DoNothing}})
	js := `{"readings": [{"name": "d", "node": "St.Dist", "kind": "text"}],
	  "fields": [{"name": "task.distance", "type": "number", "from": "d"}]`
	if progress {
		js += `, "progress": [{"field": "task.distance", "on": "decrease"}]`
	}
	var spec state.Spec
	if err := json.Unmarshal([]byte(js+"}"), &spec); err != nil {
		t.Fatal(err)
	}
	r.State = &spec
	far := 5.0
	r.Nodes = append(r.Nodes,
		Node{Name: "Loop", Recognition: Recognition{Type: DirectHit}, Action: Action{Type: DoNothing}, Next: []Ref{{Node: "Walk"}}},
		Node{Name: "Walk", Recognition: Recognition{Type: node.State, State: &state.Params{When: state.Cond{Field: "task.distance", Min: &far}}},
			Action: Action{Type: DoNothing}, Next: []Ref{{Node: "Walk"}}})
	return r
}

func pipelineOf(t *testing.T, r Recipe) map[string]struct {
	Next   []string `json:"next"`
	Action struct {
		Param map[string]any `json:"param"`
	} `json:"action"`
} {
	t.Helper()
	raw, err := r.MaaPipeline()
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]struct {
		Next   []string `json:"next"`
		Action struct {
			Param map[string]any `json:"param"`
		} `json:"action"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// A state that declares progress gets the engine's stall candidate at the
// head of every list that decides on the state, and nowhere else.
func TestProgressAddsTheStallCandidate(t *testing.T) {
	p := pipelineOf(t, stateLoop(t, true))
	stall, ok := p[StallNode]
	if !ok {
		t.Fatal("no stall candidate")
	}
	if got := stall.Action.Param["custom_action"]; got != node.Resolve {
		t.Fatalf("stall action %v", got)
	}
	for _, name := range []string{"Loop", "Walk"} {
		if next := p[name].Next; len(next) != 2 || next[0] != "[JumpBack]"+StallNode {
			t.Fatalf("%s next %v", name, next)
		}
	}
	for name, n := range p {
		if name != "Loop" && name != "Walk" && slices.Contains(n.Next, "[JumpBack]"+StallNode) {
			t.Fatalf("%s decides on no state but got the stall candidate", name)
		}
	}
	// without progress there is nothing to stall on
	if _, ok := pipelineOf(t, stateLoop(t, false))[StallNode]; ok {
		t.Fatal("stall candidate without progress")
	}
	// the name is the engine's
	r := stateLoop(t, true)
	r.Nodes = append(r.Nodes, Node{Name: StallNode, Recognition: Recognition{Type: DirectHit}, Action: Action{Type: DoNothing}})
	if err := r.Validate(); err == nil {
		t.Fatal("a recipe node took the stall candidate's name")
	}
}
