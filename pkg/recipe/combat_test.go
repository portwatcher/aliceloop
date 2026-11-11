package recipe

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/combat"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/node"
)

func fightParams() *node.CombatParams {
	return &node.CombatParams{
		Spec: combat.Spec{
			ClientSize: [2]int{2560, 1440},
			Name:       combat.Box{1000, 30, 600, 50}, NameColor: combat.Color{Lo: [3]uint8{200, 150, 0}, Hi: [3]uint8{255, 230, 110}}, NameMin: 500,
			Marker: []combat.Box{{200, 420, 1005, 830}}, MarkerColor: combat.Color{Lo: [3]uint8{210, 35, 60}, Hi: [3]uint8{255, 72, 165}}, MarkerMin: 30,
			HP: combat.Box{925, 1284, 307, 4}, HPColor: combat.Color{Lo: [3]uint8{180, 0, 0}, Hi: [3]uint8{255, 90, 130}},
			Skills: []combat.Skill{{Name: "basic", Key: "LMB"}},
		},
		HFOVDeg: 74.8, YawPxPerDegree: 7.2, Far: "Lbl.Notice", Exit: []string{"Lbl.Confirm"}, TimeoutMS: 120000,
	}
}

// AliceCombat is one custom action whose parameters are the fight's spec
// and the recipe nodes it reads; a node it names must exist.
func TestCombatNodeValidatesAndGenerates(t *testing.T) {
	b := MenuChain()
	b.Nodes = append(b.Nodes, Node{Name: "Fight", Recognition: Recognition{Type: DirectHit}, Action: Action{Type: node.Combat, Combat: fightParams()}})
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
	if act["type"] != "Custom" || param["custom_action"] != node.Combat || param["custom_action_param"] == nil {
		t.Fatalf("%v", act)
	}
	b.Nodes[len(b.Nodes)-1].Action.Combat.Far = "Nowhere"
	if err := b.Validate(); err == nil || !strings.Contains(err.Error(), "Nowhere") {
		t.Fatalf("a fight reading a missing node: %v", err)
	}
	b.Nodes[len(b.Nodes)-1].Action.Combat = fightParams()
	b.Nodes[len(b.Nodes)-1].Action.Combat.YawPxPerDegree = -1
	if err := b.Validate(); err == nil || !strings.Contains(err.Error(), "yaw_px_per_degree") {
		t.Fatalf("a fight with a negative mouse gain: %v", err)
	}
	// no gain: the machine's calibration profile gives it at run time
	b.Nodes[len(b.Nodes)-1].Action.Combat.YawPxPerDegree = 0
	if err := b.Validate(); err != nil {
		t.Fatalf("a fight leaving the gain to the profile: %v", err)
	}
	b.Nodes[len(b.Nodes)-1].Action.Combat = fightParams()
	b.Nodes[len(b.Nodes)-1].Action.Combat.WaitForHitMS = 200000
	if err := b.Validate(); err == nil || !strings.Contains(err.Error(), "wait_for_hit_ms") {
		t.Fatalf("a defence waiting longer than the fight: %v", err)
	}
	b.Nodes[len(b.Nodes)-1].Action.Combat.WaitForHitMS = 1500
	if err := b.Validate(); err != nil || b.Nodes[len(b.Nodes)-1].Action.Combat.Params().WaitHitMS != 1500 {
		t.Fatalf("a defence: %v", err)
	}
}

// A key name the platform's driver does not know fails the check: a fight's
// skill, a leg's take-off.
func TestKeyNamesAreCheckedAgainstThePlatform(t *testing.T) {
	b := MenuChain()
	b.Nodes = append(b.Nodes, Node{Name: "Fight", Recognition: Recognition{Type: DirectHit}, Action: Action{Type: node.Combat, Combat: fightParams()}})
	fight := b.Nodes[len(b.Nodes)-1].Action.Combat
	fight.Spec.Skills = append(fight.Spec.Skills, combat.Skill{Name: "typo", Key: "SHIFTT"})
	if err := b.Validate(); err == nil || !strings.Contains(err.Error(), "SHIFTT") {
		t.Fatalf("a skill key typo: %v", err)
	}
	fight.Spec.Skills = fight.Spec.Skills[:1]
	fight.Evade = "SHIFT"
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	b.Game.Platform = PlatformAndroid
	if err := b.Validate(); err == nil || !strings.Contains(err.Error(), "android") {
		t.Fatalf("SHIFT and LMB on Android: %v", err)
	}
}

// A hud_marker leg's marker node must give boxes where the marker is.
func TestMarkerLegChecksItsNodes(t *testing.T) {
	b := MenuChain()
	leg := node.NavigateParams{
		Target:   node.TargetSpec{Kind: node.TargetHUDMarker, Marker: &node.MarkerSpec{Node: "Marker", Arrive: []string{"Wait.Loading"}, TakeOff: "V"}},
		Controls: nav.Controls{YawPxPerDegree: 7.2}, TimeoutMS: 60000,
	}
	b.Nodes = append(b.Nodes,
		Node{Name: "Marker", Recognition: Recognition{Type: And, AllOf: []string{"Wait.Loading"}}, Action: Action{Type: DoNothing}},
		Node{Name: "Seek", Recognition: Recognition{Type: DirectHit}, Action: Action{Type: node.Navigate, Navigate: &leg}})
	if err := b.Validate(); err == nil || !strings.Contains(err.Error(), "no box of its own") {
		t.Fatalf("an And node as the marker: %v", err)
	}
	b.Nodes[len(b.Nodes)-2].Recognition = Recognition{Type: ColorMatch, Color: &ColorParams{Method: 4, Lower: [][]int{{200, 0, 0}}, Upper: [][]int{{255, 60, 60}}, Count: 5}}
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	leg.Target.Marker.TakeOff = "VV"
	if err := b.Validate(); err == nil || !strings.Contains(err.Error(), "VV") {
		t.Fatalf("a take-off key typo: %v", err)
	}
}
