package bettergi

import (
	"errors"
	"fmt"

	"github.com/portwatcher/aliceloop/pkg/node"
)

// Class says whether AliceLoop can run a BetterGI construct today.
type Class string

const (
	// Mapped: an existing node type expresses it from the pack's data.
	Mapped Class = "mapped"
	// NeedsData: an existing node type expresses it, but it needs owner or
	// game data the pack does not carry (team slots, a pickup template).
	NeedsData Class = "needs_data"
	// EngineGap: no AliceLoop node type does it yet.
	EngineGap Class = "engine_gap"
	// OutOfFrame: the route is not on the map frame this pack describes.
	OutOfFrame Class = "out_of_frame"
	// Invalid: the source cannot be converted at all.
	Invalid Class = "invalid"
)

// Verdict is the classification of one construct.
type Verdict struct {
	Class Class `json:"class"`
	// Node is the AliceLoop/Maa node type that runs it, when there is one.
	Node   string `json:"node,omitempty"`
	Reason string `json:"reason"`
}

// Gap is one reason a route cannot run, by the construct that causes it.
type Gap struct {
	Class   Class  `json:"class"`
	Subject string `json:"subject"`
	Reason  string `json:"reason"`
}

// WaypointTypeVerdict classifies a BetterGI waypoint type (WaypointType.cs).
func WaypointTypeVerdict(t string) Verdict {
	switch t {
	case "path":
		return Verdict{Mapped, "AliceNavigate", "pass-through route_waypoint of a navigate leg"}
	case "target":
		return Verdict{Mapped, "AliceNavigate", "route_waypoint that ends a navigate leg's approach; its action runs on arrival"}
	case "teleport":
		return Verdict{EngineGap, "", "teleport to coordinate: needs a map-UI node that selects the teleport waypoint at a world coordinate (map_poi / map_marker are reserved)"}
	case "orientation":
		return Verdict{EngineGap, "", "orientation: turning the camera toward a coordinate without moving has no node"}
	}
	return Verdict{EngineGap, "", fmt.Sprintf("waypoint type %q is unknown to BetterGI's WaypointType", t)}
}

// MoveModeVerdict classifies a move mode by asking node.Route itself, so the
// report follows the engine as move modes are implemented.
func MoveModeVerdict(mode string) Verdict {
	probe := node.Route{ID: "probe", Waypoints: []node.RouteWaypoint{{ID: "p", Move: mode}}}
	err := probe.Validate()
	switch {
	case err == nil:
		return Verdict{Mapped, "AliceNavigate", "ground steering"}
	case errors.Is(err, node.ErrNotImplemented):
		return Verdict{EngineGap, "", "AliceNavigate move " + mode + ": " + node.ErrNotImplemented.Error()}
	}
	return Verdict{Invalid, "", err.Error()}
}

// LocalizerVerdict asks AliceNavigate whether the minimap localizer, the only
// way to localize in the Teyvat frame, is implemented in this build. Where it
// is, a route still needs what a pack cannot carry: the minimap's circle and
// scale on the owner's client and the world map image.
func LocalizerVerdict() Verdict {
	probe := node.MinimapSpec{Center: [2]int{140, 104}, Radius: 78, Arrow: 14, Frame: TeyvatFrameID, Scale: 1}
	p := node.NavigateParams{
		Localizer:     node.LocalizerSpec{Kind: node.LocalizerMinimap, Minimap: &probe},
		Target:        node.TargetSpec{Kind: node.TargetRouteWaypoint, Route: "probe"},
		ArrivalRadius: 4, MaxSteps: 1, TimeoutMS: 1,
	}
	err := p.Validate()
	switch {
	case err == nil:
		return Verdict{NeedsData, "AliceNavigate", "minimap localizer: the minimap's circle, pointer and scale measured on the owner's client, and the world map image " + TeyvatMapID + ", which a pack never contains"}
	case errors.Is(err, node.ErrNotImplemented):
		return Verdict{EngineGap, "", "AliceNavigate localizer minimap: " + node.ErrNotImplemented.Error() + " (Genshin's HUD shows no coordinates, so hud_coords cannot localize)"}
	}
	return Verdict{EngineGap, "", err.Error()}
}

// actionVerdicts covers BetterGI's ActionFactory handlers. Actions whose
// handler was read for this table say what it does; the rest are BetterGI
// handlers with no AliceLoop counterpart.
var actionVerdicts = map[string]Verdict{
	"log_output":        {Mapped, "DoNothing", "writes a log line; a DoNothing node (the message stays in the source route)"},
	"fight":             {EngineGap, "", "auto-fight (AutoFightHandler): team recognition, strategy selection and fight-end detection have no node"},
	"stop_flying":       {EngineGap, "", "plunge while gliding (StopFlyingHandler): runs before arrival and waits on BetterGI's motion-status recognition"},
	"up_down_grab_leaf": {EngineGap, "", "four-leaf sigil (UpDownGrabLeafHandler): runs before arrival and needs sigil recognition"},
	"force_tp":          {EngineGap, "", "teleport from the current point: map-UI teleport has no node"},
	"pick_around":       {EngineGap, "", "search around for pickups (PickAroundHandler) has no node"},
	"nahida_collect":    {EngineGap, "", "Nahida hold-E sweep collection (NahidaCollectHandler) needs team recognition and camera sweeps"},
	"hydro_collect":     {EngineGap, "", "elemental collection (ElementalCollectHandler) needs team recognition to pick a character of the element"},
	"electro_collect":   {EngineGap, "", "elemental collection (ElementalCollectHandler) needs team recognition to pick a character of the element"},
	"anemo_collect":     {EngineGap, "", "elemental collection (ElementalCollectHandler) needs team recognition to pick a character of the element"},
	"pyro_collect":      {EngineGap, "", "elemental collection (ElementalCollectHandler) needs team recognition to pick a character of the element"},
	"mining":            {EngineGap, "", "mining (MiningHandler) has no node"},
	"linnea_mining":     {EngineGap, "", "Linnea mining (LinneaMiningHandler) has no node"},
	"fishing":           {EngineGap, "", "fishing (FishingHandler) has no node"},
	"exit_and_relogin":  {EngineGap, "", "exit and relogin (ExitAndReloginHandler) has no node"},
	"wonderland_cycle":  {EngineGap, "", "enter and exit Miliastra Wonderland (EnterAndExitWonderlandHandler) has no node"},
	"set_time":          {EngineGap, "", "set the in-game time (SetTimeHandler) has no node"},
	"use_gadget":        {EngineGap, "", "use the equipped gadget (UseGadgetHandler) has no node"},
	"pick_up_collect":   {EngineGap, "", "gather materials (PickUpCollectHandler) has no node"},
	"normal_attack":     {EngineGap, "", "normal attack (NormalAttackHandler) has no node"},
	"elemental_skill":   {EngineGap, "", "elemental skill (ElementalSkillHandler) has no node"},
}

// ActionVerdict classifies a waypoint action with its parameters. For
// combat_script it also returns the translated inline script.
func ActionVerdict(action, params string) (Verdict, *Script) {
	if action == "" {
		return Verdict{Mapped, "", "no action"}, nil
	}
	if action == "combat_script" {
		if params == "" {
			return Verdict{Invalid, "", "combat_script needs a script in action_params"}, nil
		}
		s := ParseScript(params, true)
		return ScriptVerdict(s), &s
	}
	if v, ok := actionVerdicts[action]; ok {
		return v, nil
	}
	return Verdict{EngineGap, "", fmt.Sprintf("action %q is unknown to BetterGI's ActionFactory", action)}, nil
}

// ScriptVerdict classifies a translated combat script: mapped when every
// command translates and only the current character acts, needs_data when
// it also switches to named characters (the owner's team slots decide the
// switch keys), engine_gap when a command has no translation.
func ScriptVerdict(s Script) Verdict {
	if s.Error != "" {
		return Verdict{Invalid, "", "BetterGI rejects the script: " + s.Error}
	}
	if u := s.Unsupported(); len(u) > 0 {
		return Verdict{EngineGap, "", fmt.Sprintf("%s: %s", u[0].Source, u[0].Unsupported)}
	}
	if s.Named() {
		return Verdict{NeedsData, "ClickKey/LongPressKey/Click/LongPress/DoNothing", "switches to named characters: needs the owner's team slots"}
	}
	return Verdict{Mapped, "ClickKey/LongPressKey/Click/LongPress/DoNothing", "key and mouse macro on the current character"}
}

// autoPickVerdict covers BetterGI's realtime AutoPick trigger, on for every
// route unless its config turns it off.
var autoPickVerdict = Verdict{NeedsData, "TemplateMatch + ClickKey F (AliceNavigate reflex)", "auto-pick: a reflex node that presses F on the pickup prompt; the prompt template is game artwork the pack does not carry"}
