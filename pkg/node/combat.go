package node

import (
	"fmt"
	"math"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/combat"
	"github.com/portwatcher/aliceloop/pkg/turn"
)

// CombatParams is AliceCombat: one fight inside a single custom action,
// fought the way a player fights (pkg/combat). The pipeline waits while it
// runs; the action reads the screen itself and ends when no enemy is left,
// a node in Exit hits, or TimeoutMS passes.
//
//	{"spec": {...}, "hfov_deg": 74.8, "yaw_px_per_degree": 7.2,
//	 "far": "Tgt.Far", "unwanted": "Tgt.Drop", "exit": ["Dlg.Icon"], "timeout_ms": 120000}
type CombatParams struct {
	// Spec is where the game shows the fight and the skills to use.
	Spec combat.Spec `json:"spec"`
	// HFOVDeg is the camera's horizontal field of view; YawPxPerDegree the
	// mouse's gain (aliceloop calibrate).
	HFOVDeg        float64 `json:"hfov_deg,omitempty"`
	YawPxPerDegree float64 `json:"yaw_px_per_degree"`
	// Forward walks to a target out of reach (default W); Select picks the
	// nearest enemy (default TAB).
	Forward string `json:"forward,omitempty"`
	Select  string `json:"select,omitempty"`
	// Far and Unwanted are recipe nodes read on a frame a few times a
	// second: the target is out of reach; it is not one to fight (it is
	// neither attacked nor walked at unless it hits the character). Exit
	// nodes are read on every frame: the fight is over (a dialogue, a
	// death's choices), and no key is pressed on a frame they were not
	// read on.
	Far      string   `json:"far,omitempty"`
	Unwanted string   `json:"unwanted,omitempty"`
	Exit     []string `json:"exit,omitempty"`
	// Forbid is the node that says the target must not be attacked at all,
	// a hit or not (a trap, the quest object being searched): unwanted is
	// a preference a hit overrides, forbid a rule it does not. Hit is the
	// node that says something hit the character lately, from evidence the
	// fight did not see itself (the recipe's state saw the health or the
	// shield fall before the fight began): a defence starts answering at
	// once instead of waiting for another hit. Both are read with Far.
	Forbid string `json:"forbid,omitempty"`
	Hit    string `json:"hit,omitempty"`
	// Target, when set, is the node that says the target is selected, in
	// place of the spec's name colour (a boss named in another colour).
	// WalkBlind walks in on a far target that shows no overhead bar.
	Target    string `json:"target,omitempty"`
	WalkBlind bool   `json:"walk_blind,omitempty"`
	// StrafeMS circles the target in reach with Strafe's two keys (default
	// A and D), changing side every strafe_ms and at once when hit; 0 stands.
	StrafeMS int       `json:"strafe_ms,omitempty"`
	Strafe   [2]string `json:"strafe,omitempty"`
	// Close is the node that says the target is nearer than wanted (a
	// ranged class steps back); Danger the node that says an attack is
	// coming (a cast bar's name). Evade is the roll key (empty: never),
	// at most every evade_every_ms; heavy_hit is the share of health lost
	// within a second that rolls too (default 0.15). Back and Jump are the
	// step-back and jump keys (default S, SPACE); approach_ms is how long a
	// walk in may take before it jumps and then gives the target up.
	Close        string  `json:"close,omitempty"`
	Danger       string  `json:"danger,omitempty"`
	Evade        string  `json:"evade,omitempty"`
	EvadeEveryMS int     `json:"evade_every_ms,omitempty"`
	HeavyHit     float64 `json:"heavy_hit,omitempty"`
	Back         string  `json:"back,omitempty"`
	Jump         string  `json:"jump,omitempty"`
	ApproachMS   int     `json:"approach_ms,omitempty"`
	// GapMS, EndAfterMS and MaxSelects override the fighter's defaults
	// (pkg/combat.Defaults).
	GapMS      int `json:"gap_ms,omitempty"`
	EndAfterMS int `json:"end_after_ms,omitempty"`
	MaxSelects int `json:"max_selects,omitempty"`
	// WaitForHitMS makes the fight a defence: nothing is pressed until the
	// character's health falls, and with no hit within this long the
	// action ends at once, successfully (0: fight at once). A recipe's
	// "hurt" state (health below its maximum) also holds while health
	// regenerates after a fight; a defence answers only a hit.
	WaitForHitMS int `json:"wait_for_hit_ms,omitempty"`
	// PitchPxPerDegree is the mouse's vertical gain and InvertPitch says a
	// positive dy looks up (both from the machine's calibration profile
	// when it has them). LevelDeg levels the camera at the fight's start,
	// raised this far from the pitch's lower limit (0: never); LookDeg
	// turns the camera this far to look for a target when a Select found
	// none, up to a whole turn (0: Select once). pkg/combat.Params.
	PitchPxPerDegree float64 `json:"pitch_px_per_degree,omitempty"`
	InvertPitch      bool    `json:"invert_pitch,omitempty"`
	LevelDeg         float64 `json:"level_deg,omitempty"`
	LookDeg          float64 `json:"look_deg,omitempty"`
	// AimY holds the target's marker at this share of the screen's height
	// with the pitch (0: the pitch is left alone).
	AimY float64 `json:"aim_y,omitempty"`
	// CheckEveryMS is how often the nodes above are read (default 300);
	// the frames between are measured for aim alone. A check that updates
	// a recipe's state takes half a second and more live, so a fight
	// checked every 300 ms got about one frame a second to aim by
	// (2026-11-14).
	CheckEveryMS int `json:"check_every_ms,omitempty"`
	// FaceDeg walks in only within this many degrees of the target
	// (default 30); AimDeadbandDeg and AimResponse tune the camera's turn
	// at it (pkg/turn: default 3 and 4); CameraLagMS counts the turns sent
	// that long before a frame as not yet in it (default 0).
	FaceDeg        float64 `json:"face_deg,omitempty"`
	AimDeadbandDeg float64 `json:"aim_deadband_deg,omitempty"`
	AimResponse    float64 `json:"aim_response,omitempty"`
	CameraLagMS    int     `json:"camera_lag_ms,omitempty"`
	// TimeoutMS caps the fight (1-3600000).
	TimeoutMS int `json:"timeout_ms"`
}

func (p CombatParams) Validate() error {
	if err := p.Spec.Validate(); err != nil {
		return fmt.Errorf("%s: %w", Combat, err)
	}
	// 0 takes the gain from the machine's calibration profile at run time
	// (calibration.go); the fight fails at its start when neither has one
	if p.YawPxPerDegree < 0 || math.IsNaN(p.YawPxPerDegree) || p.HFOVDeg != 0 && (p.HFOVDeg < 20 || p.HFOVDeg > 150) {
		return fmt.Errorf("%s needs the measured yaw_px_per_degree (or 0: the machine's calibration profile) and hfov_deg 20-150", Combat)
	}
	if p.PitchPxPerDegree < 0 || math.IsNaN(p.PitchPxPerDegree) || p.LevelDeg < 0 || p.LevelDeg > 170 || p.LookDeg < 0 || p.LookDeg > 180 ||
		p.LevelDeg > 0 && p.PitchPxPerDegree == 0 || p.AimY < 0 || p.AimY >= 1 || p.AimY > 0 && p.PitchPxPerDegree == 0 {
		return fmt.Errorf("%s needs level_deg 0-170 and aim_y 0-1 with pitch_px_per_degree, and look_deg 0-180", Combat)
	}
	if p.FaceDeg < 0 || p.FaceDeg > 90 || p.AimDeadbandDeg < 0 || p.AimDeadbandDeg > 20 || p.AimResponse < 0 || p.AimResponse > 50 || p.CameraLagMS < 0 || p.CameraLagMS > 1000 {
		return fmt.Errorf("%s needs face_deg 0-90, aim_deadband_deg 0-20, aim_response 0-50 and camera_lag_ms 0-1000", Combat)
	}
	if p.CheckEveryMS < 0 || p.CheckEveryMS > 10000 {
		return fmt.Errorf("%s check_every_ms must be 0-10000", Combat)
	}
	if p.StrafeMS < 0 || p.StrafeMS > 60000 {
		return fmt.Errorf("%s strafe_ms must be 0-60000", Combat)
	}
	if p.TimeoutMS < 1 || p.TimeoutMS > 3600000 || p.GapMS < 0 || p.GapMS > 10000 || p.EndAfterMS < 0 || p.EndAfterMS > 600000 || p.MaxSelects < 0 || p.MaxSelects > 1000 {
		return fmt.Errorf("%s needs timeout_ms 1-3600000, gap_ms 0-10000, end_after_ms 0-600000 and max_selects 0-1000", Combat)
	}
	if p.EvadeEveryMS < 0 || p.EvadeEveryMS > 60000 || p.HeavyHit < 0 || p.HeavyHit > 1 || p.ApproachMS < 0 || p.ApproachMS > 120000 {
		return fmt.Errorf("%s needs evade_every_ms 0-60000, heavy_hit 0-1 and approach_ms 0-120000", Combat)
	}
	if p.WaitForHitMS < 0 || p.WaitForHitMS > 60000 || p.WaitForHitMS >= p.TimeoutMS {
		return fmt.Errorf("%s wait_for_hit_ms must be 0-60000 and shorter than timeout_ms", Combat)
	}
	for _, n := range p.Nodes() {
		if strings.TrimSpace(n) != n {
			return fmt.Errorf("%s node name %q has spaces around it", Combat, n)
		}
	}
	return nil
}

// Nodes are the recipe nodes the fight reads.
func (p CombatParams) Nodes() []string {
	var out []string
	for _, n := range append([]string{p.Far, p.Unwanted, p.Target, p.Close, p.Danger, p.Forbid, p.Hit}, p.Exit...) {
		if n != "" {
			out = append(out, n)
		}
	}
	return out
}

// Params is the fighter's tuning.
func (p CombatParams) Params() combat.Params {
	return combat.Params{HFOVDeg: p.HFOVDeg, YawPxPerDeg: p.YawPxPerDegree, Forward: p.Forward, Select: p.Select,
		GapMS: p.GapMS, EndAfterMS: p.EndAfterMS, MaxSelects: p.MaxSelects, WalkBlind: p.WalkBlind,
		StrafeLeft: or(p.Strafe[0], "A"), StrafeRight: or(p.Strafe[1], "D"), StrafeMS: p.StrafeMS,
		Evade: p.Evade, EvadeEveryMS: p.EvadeEveryMS, HeavyHit: p.HeavyHit, Back: p.Back, Jump: p.Jump, ApproachMS: p.ApproachMS,
		WaitHitMS: p.WaitForHitMS, PitchPxPerDeg: p.pitchGain(), LevelDeg: p.LevelDeg, LookDeg: p.LookDeg, AimY: p.AimY,
		FaceDeg: p.FaceDeg, CameraLagMS: p.CameraLagMS, Turn: p.turn()}
}

// turn is the fight's camera turn: the fighter's default with the
// recipe's dead band and response, or zero (the default) when it sets
// neither.
func (p CombatParams) turn() turn.Params {
	if p.AimDeadbandDeg == 0 && p.AimResponse == 0 {
		return turn.Params{}
	}
	t := combat.Defaults.Turn
	if p.AimDeadbandDeg > 0 {
		t.DeadbandDeg = p.AimDeadbandDeg
	}
	if p.AimResponse > 0 {
		t.Response = p.AimResponse
	}
	return t
}

// pitchGain is the vertical gain signed so that a positive one looks down.
func (p CombatParams) pitchGain() float64 {
	if p.InvertPitch {
		return -p.PitchPxPerDegree
	}
	return p.PitchPxPerDegree
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
