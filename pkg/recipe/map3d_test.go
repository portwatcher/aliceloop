package recipe

import (
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/node"
)

// A map3d leg follows a map on the machine, so the recipe carries no route
// attachment, only the game's HUD boxes and field of view.
func TestMap3DLegNeedsNoRouteAttachment(t *testing.T) {
	b := MenuChain()
	b.Nodes = append(b.Nodes, Node{Name: "Swim", Recognition: Recognition{Type: DirectHit}, Action: Action{Type: node.Navigate, Navigate: &node.NavigateParams{
		Localizer: node.LocalizerSpec{Kind: node.LocalizerMap3D, Map3D: &node.Map3DSpec{Map: "clione-v2", HUD: [][4]float64{{0, 0, 0.2, 0.05}}, HFOVDeg: 74.8}},
		Target:    node.TargetSpec{Kind: node.TargetMapRoute, From: 1926, To: 1944},
		Steering:  nav.SteeringCamera3D, ArrivalRadius: 2, MaxSteps: 300, TimeoutMS: 120000}}})
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
	l, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, n := range l.Nodes {
		if p := n.Action.Navigate; p != nil && p.Localizer.Map3D != nil && p.Localizer.Map3D.Map == "clione-v2" && p.Target.To == 1944 {
			found = true
		}
	}
	if !found {
		t.Fatal("the map3d leg did not survive Write and Load")
	}
	b.Nodes[len(b.Nodes)-1].Action.Navigate.Target.Route = "r"
	if err := b.Validate(); err == nil || !strings.Contains(err.Error(), "map_route") {
		t.Fatalf("a map_route naming an attachment: %v", err)
	}
}

// A follow leg is AliceNavigate with follow steering: its block and the
// sprint controls survive Write and Load.
func TestFollowLegRoundTrips(t *testing.T) {
	b := MenuChain()
	b.Nodes = append(b.Nodes, Node{Name: "Front", Recognition: Recognition{Type: DirectHit}, Action: Action{Type: node.Navigate, Navigate: &node.NavigateParams{
		Localizer: node.LocalizerSpec{Kind: node.LocalizerMap3D, Map3D: &node.Map3DSpec{Map: "clione-v2", HFOVDeg: 74.8}},
		Target:    node.TargetSpec{Kind: node.TargetMapRoute, From: 1883},
		Steering:  nav.SteeringFollow, Follow: &node.FollowSpec{Swim: [][2]float64{{1924, 1948}}},
		Controls:      nav.Controls{Sprint: "SHIFT", YawPxPerDegree: 7.2, PitchPxPerDegree: 13.6},
		ArrivalRadius: 1, MaxSteps: 3000, TimeoutMS: 300000}}})
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
	l, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range l.Nodes {
		if p := n.Action.Navigate; p != nil && p.Follow != nil && len(p.Follow.Swim) == 1 && p.Controls.Sprint == "SHIFT" && p.Steering == nav.SteeringFollow {
			return
		}
	}
	t.Fatal("the follow leg did not survive Write and Load")
}

// A follow leg's signals are pipeline nodes: one the recipe does not have
// is refused, and the blind stretches and signals survive Write and Load.
func TestFollowLegSignalsNameNodes(t *testing.T) {
	leg := func(signal string) Recipe {
		b := MenuChain()
		b.Nodes = append(b.Nodes, Node{Name: "Front", Recognition: Recognition{Type: DirectHit}, Action: Action{Type: node.Navigate, Navigate: &node.NavigateParams{
			Localizer: node.LocalizerSpec{Kind: node.LocalizerMap3D, Map3D: &node.Map3DSpec{Map: "clione-v2", HFOVDeg: 74.8}},
			Target:    node.TargetSpec{Kind: node.TargetMapRoute, From: 1883},
			Steering:  nav.SteeringFollow,
			Follow: &node.FollowSpec{Blind: [][2]float64{{1924.3, 1926.4}}, FixIntervalMS: 500,
				Signals: []node.FollowSignal{{Node: signal, At: []float64{1924.5}}}},
			Controls:      nav.Controls{YawPxPerDegree: 7.2, PitchPxPerDegree: 13.6},
			ArrivalRadius: 1, MaxSteps: 3000, TimeoutMS: 300000}}})
		return b
	}
	if err := leg("No.Such.Node").Validate(); err == nil || !strings.Contains(err.Error(), "No.Such.Node") {
		t.Fatalf("a signal naming no node: %v", err)
	}
	b := leg(MenuChain().Nodes[0].Name)
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
	l, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range l.Nodes {
		if p := n.Action.Navigate; p != nil && p.Follow != nil && len(p.Follow.Blind) == 1 && len(p.Follow.Signals) == 1 && p.Follow.FixIntervalMS == 500 {
			return
		}
	}
	t.Fatal("the blind stretches and signals did not survive Write and Load")
}
