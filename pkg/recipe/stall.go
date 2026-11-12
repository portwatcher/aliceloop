package recipe

import (
	"fmt"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/resolver"
	"github.com/portwatcher/aliceloop/pkg/state"
)

// StallNode is the engine's stall candidate (docs/state-design.md §8). A
// recipe whose state declares progress gets it at the head of every next
// list that decides on the state (one with an AliceState candidate): when
// the task made no progress for the state's stall period, it raises a
// stalled blocker, the resolver chain runs one rung of the recovery
// ladder, and the run jumps back to the list it came from. A recipe does
// not write it; what is excused goes in the state's stall block.
const StallNode = "Alice.Stalled"

// stalls says whether the generated pipeline carries the stall candidate.
func (b Recipe) stalls() bool {
	return b.State != nil && b.State.StallAfter() > 0
}

// stallNode is the stall candidate as a recipe node.
func (b Recipe) stallNode() Node {
	var fields []string
	for _, p := range b.State.Progress {
		if p.Node != "" {
			fields = append(fields, p.Node+" effect")
		} else {
			fields = append(fields, p.Field+" "+p.On)
		}
	}
	yes := true
	reason := fmt.Sprintf("no progress on the task for %d s (progress: %s)", int(b.State.StallAfter().Seconds()), strings.Join(fields, ", "))
	zero := 0
	return Node{
		Name:        StallNode,
		Recognition: Recognition{Type: node.State, State: &state.Params{When: state.Cond{Field: state.AgentStalled, Is: &yes}}},
		Action:      Action{Type: node.Resolve, Resolve: &node.ResolveParams{Kind: resolver.KindStalled, Reason: reason}},
		PostDelayMS: &zero,
	}
}

// decidesOnState says whether a next list has an AliceState candidate.
func decidesOnState(next []Ref, idx map[string]*Node) bool {
	for _, r := range next {
		if n := idx[r.Node]; n != nil && !r.Anchor && n.Recognition.Type == node.State {
			return true
		}
	}
	return false
}

// withStall is the nodes the pipeline is generated from: the recipe's, and
// with the stall candidate when the state declares progress and a next
// list decides on it.
func (b Recipe) withStall() []Node {
	if !b.stalls() {
		return b.Nodes
	}
	idx := make(map[string]*Node, len(b.Nodes))
	for i := range b.Nodes {
		idx[b.Nodes[i].Name] = &b.Nodes[i]
	}
	out := make([]Node, 0, len(b.Nodes)+1)
	used := false
	for _, n := range b.Nodes {
		if decidesOnState(n.Next, idx) {
			n.Next = append([]Ref{{Node: StallNode, JumpBack: true}}, n.Next...)
			used = true
		}
		out = append(out, n)
	}
	if !used {
		return b.Nodes
	}
	return append(out, b.stallNode())
}
