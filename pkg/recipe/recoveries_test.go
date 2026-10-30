package recipe

import (
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/node"
)

func TestRecoveriesAndAbsentValidate(t *testing.T) {
	r := MenuChain()
	r.Nodes = append(r.Nodes,
		Node{Name: "Esc", Recognition: Recognition{Type: DirectHit}, Action: Action{Type: ClickKey, Keys: []int{27}}},
		Node{Name: "NoTeleport", Recognition: Recognition{Type: node.Absent, Absent: &node.AbsentParams{Node: "Find.Teleport"}}, Action: Action{Type: DoNothing}},
		Node{Name: "Either", Recognition: Recognition{Type: Or, AnyOf: []string{"NoTeleport", "Done"}}, Action: Action{Type: DoNothing}})
	r.Recoveries = []Recovery{{Node: "Esc", Description: "Press ESC once"}}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	pipeline, err := r.MaaPipeline()
	if err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(string(pipeline)), "")
	if !strings.Contains(flat, `"custom_recognition":"AliceAbsent"`) || !strings.Contains(flat, `{"node":"Find.Teleport"}`) {
		t.Fatalf("pipeline lacks the absent node: %s", pipeline)
	}
	for name, bad := range map[string]func(*Recipe){
		"unknown recovery node": func(r *Recipe) { r.Recoveries = []Recovery{{Node: "Nope", Description: "x"}} },
		"blank description":     func(r *Recipe) { r.Recoveries = []Recovery{{Node: "Esc", Description: " "}} },
		"duplicate": func(r *Recipe) {
			r.Recoveries = []Recovery{{Node: "Esc", Description: "a"}, {Node: "Esc", Description: "b"}}
		},
		"absent of unknown":   func(r *Recipe) { r.Nodes[len(r.Nodes)-2].Recognition.Absent = &node.AbsentParams{Node: "Nope"} },
		"absent without node": func(r *Recipe) { r.Nodes[len(r.Nodes)-2].Recognition.Absent = &node.AbsentParams{} },
	} {
		rr := r
		rr.Nodes = append([]Node(nil), r.Nodes...)
		bad(&rr)
		if err := rr.Validate(); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}
