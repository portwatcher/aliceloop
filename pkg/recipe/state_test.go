package recipe

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/state"
)

func TestStateBlockAndAliceStateValidate(t *testing.T) {
	r := MenuChain()
	r.Nodes = append(r.Nodes, Node{Name: "St.Teleport", Recognition: Recognition{Type: OCR, OCR: &OCRParams{}}, Action: Action{Type: DoNothing}})
	var spec state.Spec
	if err := json.Unmarshal([]byte(`{
	  "readings": [{"name": "tp", "node": "St.Teleport", "kind": "text"}],
	  "fields": [{"name": "ui.teleport", "type": "bool", "from": "tp"}]}`), &spec); err != nil {
		t.Fatal(err)
	}
	r.State = &spec
	is := true
	r.Nodes = append(r.Nodes, Node{Name: "Can.Teleport", Recognition: Recognition{Type: node.State,
		State: &state.Params{When: state.Cond{Field: "ui.teleport", Is: &is}}}, Action: Action{Type: DoNothing}})
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	pipeline, err := r.MaaPipeline()
	if err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(string(pipeline)), "")
	if !strings.Contains(flat, `"custom_recognition":"AliceState"`) || !strings.Contains(flat, `"field":"ui.teleport"`) {
		t.Fatalf("pipeline lacks the state node: %s", pipeline)
	}
	for name, bad := range map[string]func(*Recipe){
		"no state block": func(r *Recipe) { r.State = nil },
		"unknown field": func(r *Recipe) {
			r.Nodes[len(r.Nodes)-1].Recognition.State = &state.Params{When: state.Cond{Field: "ui.nope", Is: &is}}
		},
		"reading of an undefined node": func(r *Recipe) {
			s := *r.State
			s.Readings = []state.ReadingSpec{{Name: "tp", Node: "Nope", Kind: "text"}}
			r.State = &s
		},
	} {
		rr := r
		rr.Nodes = append([]Node(nil), r.Nodes...)
		bad(&rr)
		if err := rr.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A node that presses a key on a value only an empty reading gives acts on
// nothing read; the same condition on a node without input is allowed.
func TestAliceStateRefusesAnInputOnAnEmptyReading(t *testing.T) {
	r := MenuChain()
	r.Nodes = append(r.Nodes, Node{Name: "St.Prompt", Recognition: Recognition{Type: OCR, OCR: &OCRParams{}}, Action: Action{Type: DoNothing}})
	var spec state.Spec
	if err := json.Unmarshal([]byte(`{
	  "readings": [{"name": "prompt", "node": "St.Prompt", "kind": "text"}],
	  "fields": [{"name": "ui.prompt_kind", "type": "enum", "from": "prompt", "default": "other", "empty": "none",
	              "map": [{"value": "talk", "match": "^F ?Talk"}]}]}`), &spec); err != nil {
		t.Fatal(err)
	}
	r.State = &spec
	none := "none"
	when := state.Cond{Field: "ui.prompt_kind", Eq: &none}
	r.Nodes = append(r.Nodes, Node{Name: "Walk", Recognition: Recognition{Type: node.State, State: &state.Params{When: when}},
		Action: Action{Type: ClickKey, Keys: []int{87}}})
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "empty reading") {
		t.Fatalf("an input on an empty reading: %v", err)
	}
	r.Nodes[len(r.Nodes)-1].Action = Action{Type: DoNothing}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
}
