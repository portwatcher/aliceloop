package fight

import (
	"errors"
	"fmt"
	"slices"

	"github.com/portwatcher/aliceloop/pkg/turn"
)

// How a game gives the character a target.
const (
	// AcquireOnAttack: attacking selects an enemy nearby by itself.
	AcquireOnAttack = "on_attack"
	// AcquireKey: a key selects the next enemy (Tab, a lock key).
	AcquireKey = "key"
)

// Who turns the character at its target, and who walks it into reach.
const (
	Auto   = "auto"   // the game, when the character attacks
	Manual = "manual" // the engine
)

// Who presses the attacks.
const (
	// RotationHold: one key held runs the game's own macro.
	RotationHold = "hold"
	// RotationToggle: one key switches the game's auto-battle on and off.
	RotationToggle = "toggle"
	// RotationKeys: the engine presses the profile's keys in their order.
	RotationKeys = "keys"
)

// Where a key of the table is pressed.
const (
	KeyPrepare = "prepare" // once, when the fight has its target
	KeyEngage  = "engage"  // in the engine's own rotation
	KeyAny     = "any"     // whenever its condition holds (a potion)
)

// ModeDefend waits for a hit before it does anything, and ends at once
// when none comes.
const ModeDefend = "defend"

// Profile is what a fight needs to know about one game.
type Profile struct {
	// Roles are the roles the game declares (facts.go).
	Roles []string `json:"roles"`

	Acquire  Acquire  `json:"acquire"`
	Face     string   `json:"face"`
	Approach Approach `json:"approach"`
	Rotation Rotation `json:"rotation"`
	Evade    *Evade   `json:"evade,omitempty"`

	// Deselect lets a target go; Loot takes what a kill dropped.
	Deselect string `json:"deselect,omitempty"`
	Loot     string `json:"loot,omitempty"`

	// Reach is how near the attacks land, in RoleDistance's unit; within
	// Lead of it the rotation starts already, as a player's first swing
	// lands on arrival.
	Reach float64 `json:"reach"`
	Lead  float64 `json:"lead,omitempty"`

	Keys   []KeySpec `json:"keys,omitempty"`
	Move   Move      `json:"move"`
	Camera Camera    `json:"camera"`

	Mode      string `json:"mode,omitempty"`
	WaitHitMS int    `json:"wait_hit_ms,omitempty"`
	TimeoutMS int    `json:"timeout_ms"`

	Timing Timing `json:"timing"`
}

// Acquire is how a target is taken: Key for AcquireKey; after Tries
// attempts without one the camera turns LookDeg and tries again, up to a
// whole turn (0: never looks around).
type Acquire struct {
	Kind    string  `json:"kind"`
	Key     string  `json:"key,omitempty"`
	Tries   int     `json:"tries,omitempty"`
	LookDeg float64 `json:"look_deg,omitempty"`
}

// Approach is how the character gets into reach; Key is held for Auto
// (the rotation's key when empty). For Manual, Key, when set, is held
// while the target is selected and not on the screen, so that the game
// walks the character there, in place of a look round for it: a target
// whose mark the engine cannot see (Aion 2's watchstone, a boss without
// a bar) was looked for in circles (live, 2026-11-17).
type Approach struct {
	Kind string `json:"kind"`
	Key  string `json:"key,omitempty"`
	// Sprint, when set, runs the approach now and then (sprint.go).
	Sprint *Sprint `json:"sprint,omitempty"`
}

// Rotation is who attacks, and the key of a hold or a toggle.
type Rotation struct {
	Kind string `json:"kind"`
	Key  string `json:"key,omitempty"`
}

// Evade rolls aside when danger shows or a heavy hit lands (health down by
// HeavyHit within a second; 0: only on danger). Release lets the held keys
// go first.
type Evade struct {
	Key           string  `json:"key"`
	Release       bool    `json:"release,omitempty"`
	MinIntervalMS int     `json:"min_interval_ms,omitempty"`
	HeavyHit      float64 `json:"heavy_hit,omitempty"`
}

// KeySpec is one key the engine presses itself.
type KeySpec struct {
	Name   string `json:"name"`
	Key    string `json:"key"`
	Phase  string `json:"phase"`
	HoldMS int    `json:"hold_ms,omitempty"`
	// Slot: the key has a slot whose readiness SlotRole(Name) gives;
	// without one it is always ready and its presses cannot be confirmed.
	Slot bool `json:"slot,omitempty"`
	// When: the key has a condition, WhenRole(Name).
	When bool `json:"when,omitempty"`
	// Release lets the rotation's held key go around the press.
	Release       bool `json:"release,omitempty"`
	MinIntervalMS int  `json:"min_interval_ms,omitempty"`
}

// Move are the movement keys.
type Move struct {
	Forward string `json:"forward"`
	Back    string `json:"back,omitempty"`
	Left    string `json:"left,omitempty"`
	Right   string `json:"right,omitempty"`
	Jump    string `json:"jump,omitempty"`
}

// Camera is the mouse's gain (a calibration profile's), the camera's lag
// and how it turns. PitchPxPerDeg is positive when a positive dy looks
// down; 0 leaves the pitch alone.
//
// Follow keeps the target in view while the game faces it and walks to
// it (face and approach auto), as a player watches what they fight: the
// camera turns smoothly at the target whenever it shows, and stays where
// it is when it does not (no looking around: the game turns the
// character, and a target hidden at the screen's centre is in front).
//
// The pitch is held loosely. PitchBandDeg is how far above or below its
// line the target's mark may sit before the pitch turns, and it turns
// only to the band's edge: a mark rises and falls as its enemy nears and
// a pitch that chases it nods the whole view. PitchLimitDeg bounds how far
// a fight's pitch turns add up from where the camera was when it began: a
// mark misread low on the screen cannot press the view down to one from
// above (live, 2026-11-17, twice). 0 leaves either out.
type Camera struct {
	YawPxPerDeg   float64     `json:"yaw_px_per_degree"`
	PitchPxPerDeg float64     `json:"pitch_px_per_degree,omitempty"`
	PitchBandDeg  float64     `json:"pitch_band_deg,omitempty"`
	PitchLimitDeg float64     `json:"pitch_limit_deg,omitempty"`
	LagMS         int         `json:"lag_ms,omitempty"`
	FaceDeg       float64     `json:"face_deg,omitempty"`
	LookDegPerS   float64     `json:"look_deg_per_s,omitempty"`
	Follow        bool        `json:"follow,omitempty"`
	Turn          turn.Params `json:"turn"`
}

// Timing are the fight's time limits, in milliseconds of its own clock.
type Timing struct {
	// LostMS: a target gone this long is gone; a target off the screen
	// this long is looked for.
	LostMS int `json:"lost_ms,omitempty"`
	// VerifyMS: a target whose kind stays unread this long ends the fight.
	VerifyMS int `json:"verify_ms,omitempty"`
	// FreshMS: a number older than this is not used.
	FreshMS int `json:"fresh_ms,omitempty"`
	// NoDamageMS: attacking this long without the target's health falling
	// is a fault; CloseMS is how long the character then steps in.
	// FirstHitMS: in reach and no blow landed by then, it steps in once.
	FirstHitMS int `json:"first_hit_ms,omitempty"`
	NoDamageMS int `json:"no_damage_ms,omitempty"`
	CloseMS    int `json:"close_ms,omitempty"`
	// StuckMS without a new nearest distance starts the unsticking, a rung
	// every RungMS; UnreachableMS ends the approach.
	StuckMS       int `json:"stuck_ms,omitempty"`
	RungMS        int `json:"rung_ms,omitempty"`
	UnreachableMS int `json:"unreachable_ms,omitempty"`
	// ConfirmMS waits for a kill's evidence; LootMS for the loot, a press
	// every LootEveryMS.
	ConfirmMS   int `json:"confirm_ms,omitempty"`
	LootMS      int `json:"loot_ms,omitempty"`
	LootEveryMS int `json:"loot_every_ms,omitempty"`
	// ShortMS and LongMS are how long a fight stays open with no target:
	// with nothing in sight; with an enemy in sight or hits landing.
	ShortMS int `json:"short_ms,omitempty"`
	LongMS  int `json:"long_ms,omitempty"`
	// TryMS and PauseMS shape one attempt at a target by attacking;
	// SelectEveryMS spaces the presses of a select key.
	TryMS         int `json:"try_ms,omitempty"`
	PauseMS       int `json:"pause_ms,omitempty"`
	SelectEveryMS int `json:"select_every_ms,omitempty"`
	// KeyConfirmMS: a press whose slot has not gone to cooldown by then
	// did nothing; GapMS is the least time between two presses.
	KeyConfirmMS int `json:"key_confirm_ms,omitempty"`
	GapMS        int `json:"gap_ms,omitempty"`
	// DwellMS: an engagement is not left for an approach sooner.
	DwellMS int `json:"dwell_ms,omitempty"`
	// KillHP: a target that went with its health at or below this share
	// was killed.
	KillHP float64 `json:"kill_hp,omitempty"`
	// StaleMS: the facts of a frame older than this are not known, and no
	// key is held on them (default StaleFrame, 500); a game whose frame
	// takes long to read needs more.
	StaleMS int `json:"stale_ms,omitempty"`
}

// Defaults are the values a zero field takes.
var Defaults = Profile{
	Acquire: Acquire{Tries: 3},
	Camera: Camera{LagMS: 150, FaceDeg: 12, LookDegPerS: 120,
		Turn: turn.Params{Response: 8, MaxRateDeg: 240, MaxAccelDeg: 720, DeadbandDeg: 1.5}},
	Timing: Timing{LostMS: 500, VerifyMS: 2000, FreshMS: 1500, NoDamageMS: 3000, CloseMS: 400, FirstHitMS: 1200,
		StuckMS: 2000, RungMS: 2000, UnreachableMS: 20000, ConfirmMS: 1200, LootMS: 2500, LootEveryMS: 400,
		ShortMS: 3000, LongMS: 15000, TryMS: 1200, PauseMS: 400, SelectEveryMS: 1500,
		KeyConfirmMS: 800, GapMS: 250, DwellMS: 600, KillHP: 0.08},
}

func (p Profile) withDefaults() Profile {
	d := Defaults
	seti := func(v *int, def int) {
		if *v == 0 {
			*v = def
		}
	}
	setf := func(v *float64, def float64) {
		if *v == 0 {
			*v = def
		}
	}
	seti(&p.Acquire.Tries, d.Acquire.Tries)
	seti(&p.Camera.LagMS, d.Camera.LagMS)
	setf(&p.Camera.FaceDeg, d.Camera.FaceDeg)
	setf(&p.Camera.LookDegPerS, d.Camera.LookDegPerS)
	if p.Camera.Turn == (turn.Params{}) {
		p.Camera.Turn = d.Camera.Turn
	}
	t, dt := &p.Timing, d.Timing
	seti(&t.LostMS, dt.LostMS)
	seti(&t.VerifyMS, dt.VerifyMS)
	seti(&t.FreshMS, dt.FreshMS)
	seti(&t.NoDamageMS, dt.NoDamageMS)
	seti(&t.CloseMS, dt.CloseMS)
	seti(&t.FirstHitMS, dt.FirstHitMS)
	seti(&t.StuckMS, dt.StuckMS)
	seti(&t.RungMS, dt.RungMS)
	seti(&t.UnreachableMS, dt.UnreachableMS)
	seti(&t.ConfirmMS, dt.ConfirmMS)
	seti(&t.LootMS, dt.LootMS)
	seti(&t.LootEveryMS, dt.LootEveryMS)
	seti(&t.ShortMS, dt.ShortMS)
	seti(&t.LongMS, dt.LongMS)
	seti(&t.TryMS, dt.TryMS)
	seti(&t.PauseMS, dt.PauseMS)
	seti(&t.SelectEveryMS, dt.SelectEveryMS)
	seti(&t.KeyConfirmMS, dt.KeyConfirmMS)
	seti(&t.GapMS, dt.GapMS)
	seti(&t.DwellMS, dt.DwellMS)
	setf(&t.KillHP, dt.KillHP)
	if p.Evade != nil {
		ev := *p.Evade
		seti(&ev.MinIntervalMS, 3000)
		p.Evade = &ev
	}
	return p
}

func (p Profile) has(role string) bool { return slices.Contains(p.Roles, role) }

// Validate says what makes a profile unusable: an assist the game has no
// fact for is refused here, not found out in a fight.
func (p Profile) Validate() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf("fight: "+format, a...)) }
	if !p.has(RoleTarget) {
		bad("the game must declare %s", RoleTarget)
	}
	switch p.Acquire.Kind {
	case AcquireOnAttack:
	case AcquireKey:
		if p.Acquire.Key == "" {
			bad("acquire of kind key needs its key")
		}
	default:
		bad("acquire: unknown kind %q (on_attack, key)", p.Acquire.Kind)
	}
	if p.Face != Auto && p.Face != Manual {
		bad("face: %q is neither auto nor manual", p.Face)
	}
	switch p.Approach.Kind {
	case Auto:
		if p.Approach.Key == "" && p.Rotation.Kind != RotationHold {
			bad("an automatic approach needs a key to hold, or a rotation of kind hold")
		}
	case Manual:
		if p.Move.Forward == "" {
			bad("a manual approach needs the forward key")
		}
	default:
		bad("approach: %q is neither auto nor manual", p.Approach.Kind)
	}
	if s := p.Approach.Sprint; s != nil && (s.Key == "" || s.StaminaS < 0 || s.RestS < 0 || s.From < 0) {
		bad("approach: a sprint needs its key, and no negative stamina_s, rest_s or from")
	}
	if (p.Face == Manual || p.Approach.Kind == Manual || p.Camera.Follow) && (!p.has(RoleBearing) || p.Camera.YawPxPerDeg <= 0) {
		bad("facing, approaching or following by the engine needs %s and the camera's yaw gain", RoleBearing)
	}
	if c := p.Camera; c.PitchBandDeg < 0 || c.PitchBandDeg > 45 || c.PitchLimitDeg < 0 || c.PitchLimitDeg > 60 {
		bad("the camera's pitch_band_deg is 0-45 degrees and its pitch_limit_deg 0-60")
	}
	switch p.Rotation.Kind {
	case RotationHold:
		if p.Rotation.Key == "" {
			bad("a rotation of kind hold needs its key")
		}
	case RotationToggle:
		if p.Rotation.Key == "" || !p.has(RoleRotationOn) {
			bad("a rotation of kind toggle needs its key and %s", RoleRotationOn)
		}
	case RotationKeys:
		if !slices.ContainsFunc(p.Keys, func(k KeySpec) bool { return k.Phase == KeyEngage }) {
			bad("a rotation of kind keys needs a key of phase engage")
		}
	default:
		bad("rotation: unknown kind %q (hold, toggle, keys)", p.Rotation.Kind)
	}
	if p.has(RoleDistance) && p.Reach <= 0 {
		bad("a game with %s needs the reach", RoleDistance)
	}
	if p.Evade != nil && p.Evade.Key == "" {
		bad("evade needs its key")
	}
	if p.Mode != "" && p.Mode != ModeDefend {
		bad("mode: unknown %q (defend)", p.Mode)
	}
	if p.Mode == ModeDefend && (!p.has(RoleHit) || p.WaitHitMS <= 0) {
		bad("a defence needs %s and wait_hit_ms", RoleHit)
	}
	if p.TimeoutMS <= 0 {
		bad("timeout_ms is required")
	}
	if p.Timing.StaleMS < 0 || p.Timing.StaleMS > 5000 {
		bad("timing.stale_ms is 0-5000: no key is held on facts older than that")
	}
	names := map[string]bool{}
	for _, k := range p.Keys {
		switch {
		case k.Name == "" || k.Key == "":
			bad("a key of the table needs a name and a key")
		case names[k.Name]:
			bad("key %q is in the table twice", k.Name)
		case k.Phase != KeyPrepare && k.Phase != KeyEngage && k.Phase != KeyAny:
			bad("key %q: unknown phase %q (prepare, engage, any)", k.Name, k.Phase)
		case k.Slot && !p.has(SlotRole(k.Name)):
			bad("key %q has a slot the game does not declare (%s)", k.Name, SlotRole(k.Name))
		case k.When && !p.has(WhenRole(k.Name)):
			bad("key %q has a condition the game does not declare (%s)", k.Name, WhenRole(k.Name))
		case k.Phase == KeyAny && !k.When:
			bad("key %q of phase any needs a condition", k.Name)
		case p.Rotation.Kind == RotationHold && k.Key == p.Rotation.Key:
			bad("key %q is the rotation's held key", k.Name)
		}
		names[k.Name] = true
	}
	return errors.Join(errs...)
}
