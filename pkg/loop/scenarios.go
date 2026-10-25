package loop

import (
	"image"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func keyTap(key string) recipe.Step { return recipe.Step{Action: "key_tap", Key: key} }

// MapWalkRecipe walks a game without a coordinate HUD to a crafting bench
// found as an icon on the full map, crafts, and walks to the adventurers'
// guild found by its map label: the map_marker localizer, map_poi targets
// and ground steering. Templates name the simulator's images.
func MapWalkRecipe() *recipe.Recipe {
	mapArea := [4]float64{0, .09, 1, .91}
	r := &recipe.Recipe{Version: "1.0", Name: "simulated_map_walk", Target: recipe.Target{Driver: "sim", Platform: "windows", ScreenWidth: 640, ScreenHeight: 360},
		Perception: recipe.Perception{TickIntervalMS: 100, ROIs: map[string]recipe.ROI{
			"center_prompt": {Rect: [4]float64{.3, .5, .4, .15}, Type: "ocr_text"},
			"map_title":     {Rect: [4]float64{0, 0, 1, .08}, Type: "ocr_text"},
			"map_player":    {Rect: mapArea, Type: "template", Template: "sim:map_player"},
			"bench_icon":    {Rect: mapArea, Type: "template", Template: "sim:map_icon"},
			"map_labels":    {Rect: mapArea, Type: "ocr_text"},
		}},
		Navigation: recipe.Navigation{ArrivalRadius: 12, StuckThresholdDist: 3, StuckTicks: 2, Localizer: recipe.LocalizerMapMarker, Controls: recipe.Controls{YawPxPerDegree: 3},
			Map: &recipe.MapView{
				// Open, then zoom fully out and two notches in: a reset zoom.
				Open:   []recipe.Step{keyTap("M"), {Action: "wheel", DY: 10}, {Action: "wheel", DY: -2}},
				Opened: recipe.Condition{ROI: "map_title", Contains: "MAP"},
				Close:  []recipe.Step{keyTap("ESC")},
				Player: "map_player",
				Cone:   &recipe.ViewCone{Color: sim.ConeColor(), Tolerance: .05, Radius: 26, Inner: 9},
			}},
		Stages: []recipe.Stage{
			{ID: "to_bench", Navigate: &recipe.NavigateGoal{Target: recipe.TargetMapPOI, POI: "bench_icon"}, Until: &recipe.Condition{ROI: "center_prompt", Contains: "合成"}},
			{ID: "craft", Until: &recipe.Condition{ROI: "center_prompt", Contains: "已合成"}},
			{ID: "to_guild", Navigate: &recipe.NavigateGoal{Target: recipe.TargetMapPOI, POI: "map_labels", Text: "冒险家协会"}, Until: &recipe.Condition{ROI: "center_prompt", Contains: "凯瑟琳"}},
			{ID: "claim"},
		},
		Choices: []recipe.Choice{
			{ID: "craft_resin", Stage: "craft", Description: "Open the crafting bench", When: &recipe.Condition{ROI: "center_prompt", Contains: "合成"}, Steps: []recipe.Step{keyTap("F")}},
			{ID: "talk_to_katheryne", Stage: "claim", Description: "Claim the commission reward", Complete: true, When: &recipe.Condition{ROI: "center_prompt", Contains: "凯瑟琳"}, Steps: []recipe.Step{keyTap("F")}},
		},
	}
	r.Defaults()
	return r
}

// NewMapWalkWorld is the world MapWalkRecipe runs in: a rock on the way to
// the bench that has to be jumped.
func NewMapWalkWorld() (*sim.MapWorld, map[string]image.Image) {
	w := sim.NewMapWorld([]sim.MapPOI{
		{ID: "bench", At: recipe.Point{X: 230, Y: -100}, Prompt: "F 合成", Done: "已合成 浓缩树脂", Radius: 16},
		{ID: "guild", At: recipe.Point{X: 40, Y: -160}, Label: "冒险家协会", Prompt: "F 凯瑟琳", Radius: 16},
	}, []sim.Rock{{At: recipe.Point{X: 115, Y: -40}, Radius: 25}})
	return w, map[string]image.Image{"map_player": sim.MapPlayerTemplate(), "bench_icon": sim.MapIconTemplate()}
}

// FlightRecipe flies to a station behind the ship by servoing its HUD
// marker with mouse pitch and yaw and Q/E roll, thrusting once it is
// centered, and docks: the hud_marker target and free_6dof steering.
func FlightRecipe() *recipe.Recipe {
	r := &recipe.Recipe{Version: "1.0", Name: "simulated_free_flight", Target: recipe.Target{Driver: "sim", Platform: "windows", ScreenWidth: 640, ScreenHeight: 360},
		Perception: recipe.Perception{TickIntervalMS: 100, ROIs: map[string]recipe.ROI{
			"nav_marker":   {Rect: [4]float64{0, 0, 1, 1}, Type: "color", Color: sim.MarkerColor(), Tolerance: .05, Threshold: .0002},
			"nav_distance": {Rect: [4]float64{.35, .86, .3, .1}, Type: "ocr_number"},
			"dock_prompt":  {Rect: [4]float64{.3, .5, .4, .12}, Type: "ocr_text"},
		}},
		Navigation: recipe.Navigation{ArrivalRadius: 50, StuckThresholdDist: 20, StuckTicks: 2, Steering: recipe.SteeringFree6DOF,
			HUDMarker: &recipe.HUDMarker{Marker: "nav_marker", Distance: "nav_distance", FOVDeg: 90},
			Controls:  recipe.Controls{RollLeft: "Q", RollRight: "E", YawPxPerDegree: 6, TurnToleranceDeg: 6}},
		Stages: []recipe.Stage{
			{ID: "approach", Navigate: &recipe.NavigateGoal{Target: recipe.TargetHUDMarker}, Until: &recipe.Condition{ROI: "dock_prompt", Contains: "DOCK"}},
			{ID: "dock"},
		},
		Choices: []recipe.Choice{{ID: "dock", Stage: "dock", Description: "Request docking", Complete: true, When: &recipe.Condition{ROI: "dock_prompt", Contains: "DOCK"}, Steps: []recipe.Step{keyTap("F")}}},
	}
	r.Defaults()
	return r
}

// NewFlightSpace is the space FlightRecipe runs in: the station behind,
// left and above, with debris on the direct line that snags the ship.
func NewFlightSpace() *sim.Space {
	return sim.NewSpace(recipe.Point{X: -900, Y: 500, Z: -700}, recipe.Point{X: -405, Y: 225, Z: -315}, 150)
}

// MenuChainRecipe opens the artifact set recommended for a character and
// teleports to its domain through the menu chain 角色 → 圣遗物 → 圣遗物推荐 →
// 来源 → 传送, reading the whole screen as text: no per-page ROI exists.
func MenuChainRecipe() *recipe.Recipe {
	r := &recipe.Recipe{Version: "1.0", Name: "simulated_menu_chain", Target: recipe.Target{Driver: "sim", Platform: "windows", ScreenWidth: 640, ScreenHeight: 360},
		Perception: recipe.Perception{TickIntervalMS: 100, ROIs: map[string]recipe.ROI{"screen": {Rect: [4]float64{0, 0, 1, 1}, Type: "screen_text"}}},
		Stages: []recipe.Stage{{ID: "teleport_to_domain",
			UI:    &recipe.UIGoal{Goal: "打开桑多涅推荐圣遗物的来源并传送到秘境", Path: []string{"角色", "圣遗物", "圣遗物推荐", "来源", "传送"}, Avoid: []string{"补充树脂"}},
			Until: &recipe.Condition{ROI: "screen", Contains: "秘境门前"}}},
		Escalation: &recipe.Escalation{NoChangeRepeats: 3},
	}
	r.Defaults()
	return r
}
