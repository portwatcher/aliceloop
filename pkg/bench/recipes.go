package bench

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// writeRecipe writes a scenario's recipe into dir.
func writeRecipe(sc Scenario, dir string) error {
	switch sc.Recipe {
	case RecipeMenuChain:
		r := recipe.MenuChain()
		r.ClientSize = sc.ClientSize
		return r.Write(dir)
	case RecipePatrol:
		return writePatrol(dir)
	}
	return fmt.Errorf("unknown recipe %q", sc.Recipe)
}

// writePatrol is one AliceNavigate leg over the patrol world's three
// waypoints, localized by OCR of the HUD's coordinates, each arrival
// pressing F.
func writePatrol(dir string) error {
	var wps []node.RouteWaypoint
	for _, w := range sim.PatrolRoute() {
		wps = append(wps, node.RouteWaypoint{ID: w.ID, X: float64(sim.HUDUnit(w.X)), Y: float64(sim.HUDUnit(w.Y)), Z: float64(sim.HUDUnit(w.Z)), Action: "Interact.F"})
	}
	data, err := json.Marshal(node.Route{ID: "patrol", Units: "hud", Waypoints: wps})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "routes"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "routes", "patrol.json"), data, 0o644); err != nil {
		return err
	}
	coords := node.Reading{Name: "pos", Node: "Read.Coords", Kind: node.KindText}
	timeout := 240000
	// The HUD rounds each coordinate to tenths of a world unit. Arrive
	// 0.2 units inside the world's 4-unit pickup sphere before pressing F,
	// so rounding cannot make the recipe act just outside that sphere.
	r := recipe.Recipe{Version: recipe.Version, Name: "patrol", Entry: "Patrol",
		Game:        recipe.Game{ID: "simulator", Title: "simulator 3D world", WindowTitle: "sim", Language: "zh-CN", Platform: recipe.PlatformWindows},
		Attachments: []recipe.Attachment{{ID: "patrol", Kind: recipe.KindRoute, Path: "routes/patrol.json", SHA256: recipe.Hash(data), Source: "simulator waypoints"}},
		Nodes: []recipe.Node{
			{Name: "Patrol", Recognition: recipe.Recognition{Type: recipe.DirectHit}, Action: recipe.Action{Type: node.Navigate, Navigate: &node.NavigateParams{
				Localizer:     node.LocalizerSpec{Kind: node.LocalizerHUDCoords, Coords: &coords},
				Target:        node.TargetSpec{Kind: node.TargetRouteWaypoint, Route: "patrol"},
				Controls:      nav.Controls{YawPxPerDegree: 4},
				ArrivalRadius: 38, StuckThreshold: 6, StuckObservations: 2, MaxSteps: 200, TimeoutMS: timeout, ProgressTimeoutMS: 60000}}},
			{Name: "Interact.F", Recognition: recipe.Recognition{Type: recipe.DirectHit}, Action: recipe.Action{Type: recipe.ClickKey, Keys: []int{70}}},
			// Recognition-only OCR over the HUD line, as in the engine's
			// own navigation test: detection split the line in two.
			{Name: "Read.Coords", Recognition: recipe.Recognition{Type: recipe.OCR, ROI: &[4]int{8, 8, 320, 34}, OCR: &recipe.OCRParams{OnlyRec: true}}, Action: recipe.Action{Type: recipe.DoNothing}},
		}}
	return r.Write(dir)
}

// firstListed ranks AliceDecide's eligible candidates in the order the
// recipe lists them. The bench runs without a model, so the recipe
// author's first eligible choice stands in for a model's.
type firstListed struct{}

func (firstListed) Name() string { return "first-listed" }

func (firstListed) RankChoices(_ context.Context, _, _ string, choices []nav.Choice) ([]decider.ScoredChoice, error) {
	out := make([]decider.ScoredChoice, len(choices))
	for i, c := range choices {
		out[i] = decider.ScoredChoice{ChoiceID: c.ID, Probability: 1 / float64(i+2), Reason: "recipe order"}
	}
	return out, nil
}
