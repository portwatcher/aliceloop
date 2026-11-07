package recipe

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/combat"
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
	b.Nodes[len(b.Nodes)-1].Action.Combat.YawPxPerDegree = 0
	if err := b.Validate(); err == nil || !strings.Contains(err.Error(), "yaw_px_per_degree") {
		t.Fatalf("a fight without the mouse's gain: %v", err)
	}
}
