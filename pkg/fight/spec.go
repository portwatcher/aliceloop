package fight

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/portwatcher/aliceloop/pkg/state"
)

// Spec is a recipe's combat block: its game's profile as a recipe writes
// it, with every role given as a condition on, or a field of, the
// recipe's state (pkg/state). It is declared once; a fight's node adds
// only what differs for that fight (Params).
type Spec struct {
	// Roles gives each role a fight judges its condition on the state.
	Roles map[string]state.Cond `json:"roles"`
	// Numbers names the state field of each role a fight computes with:
	// target.hp, target.distance and self.hp. A gauge counts as its share.
	Numbers map[string]string `json:"numbers,omitempty"`
	// Marker finds the target's place on the screen (RoleBearing).
	Marker *Marker `json:"marker,omitempty"`
	// Sight finds the enemies in view, selected or not (Sighted).
	Sight *Sight `json:"sight,omitempty"`

	Acquire  Acquire  `json:"acquire"`
	Face     string   `json:"face"`
	Approach Approach `json:"approach"`
	Rotation Rotation `json:"rotation"`
	Evade    *Evade   `json:"evade,omitempty"`
	Deselect string   `json:"deselect,omitempty"`
	Loot     string   `json:"loot,omitempty"`
	Reach    float64  `json:"reach,omitempty"`
	Lead     float64  `json:"lead,omitempty"`
	Keys     []Key    `json:"keys,omitempty"`
	Move     Move     `json:"move"`
	Camera   Camera   `json:"camera"`
	Timing   Timing   `json:"timing,omitempty"`
}

// Key is a key of the table as a recipe writes it: Slot holds while the
// key is ready, When while it should be pressed.
type Key struct {
	Name          string      `json:"name"`
	Key           string      `json:"key"`
	Phase         string      `json:"phase"`
	HoldMS        int         `json:"hold_ms,omitempty"`
	Slot          *state.Cond `json:"slot,omitempty"`
	When          *state.Cond `json:"when,omitempty"`
	Release       bool        `json:"release,omitempty"`
	MinIntervalMS int         `json:"min_interval_ms,omitempty"`
}

// Marker is the selected target's mark on the screen, a name plate or a
// bar over its head: patches of Color, of at least Min pixels, inside
// Boxes and outside Ignore (the character's own bar), all in the pixels
// of the recipe's client size. The camera's horizontal field of view
// turns the mark's place into degrees; AimY is the share of the screen's
// height the pitch holds the mark at (0 leaves the pitch alone).
//
// MaxHeight and MinFill keep marks of a bar's shape: at most MaxHeight
// pixels tall (client pixels; 0 any) and filling at least MinFill of their
// bounding box (0 any). Red text, a chat line, a skill's flash or the
// ground in the colour are taller and sparse (live, 2026-11-17: the
// camera followed them down to a view from above).
type Marker struct {
	Boxes     [][4]int `json:"boxes"`
	Color     Color    `json:"color"`
	Min       int      `json:"min"`
	Ignore    [][4]int `json:"ignore,omitempty"`
	HFOVDeg   float64  `json:"hfov_deg"`
	AimY      float64  `json:"aim_y,omitempty"`
	MaxHeight int      `json:"max_height,omitempty"`
	MinFill   float64  `json:"min_fill,omitempty"`
}

// Sight is a detector for the enemies' marks on a frame, the name plates
// over their heads: a model of the local detection service (pkg/sight)
// and the classes of its that are enemies. With it a fight looks at an
// enemy before selecting it, and takes for the target's mark only one
// under an enemy's plate. Boxes, in the pixels of the recipe's client
// size, are where a plate counts (none: the marker's boxes, or the whole
// frame); a plate in the HUD is something else. The marker's hfov_deg
// turns a plate's place into degrees; without a marker HFOVDeg does.
type Sight struct {
	// Model is a name under ~/.aliceloop/sight/models, or a file.
	Model string `json:"model"`
	// Foes are the model's classes that are enemies' marks.
	Foes []string `json:"foes"`
	// Conf is the least score of a box; 0 is the service's own.
	Conf    float64  `json:"conf,omitempty"`
	Boxes   [][4]int `json:"boxes,omitempty"`
	HFOVDeg float64  `json:"hfov_deg,omitempty"`
}

// Color is an inclusive RGB range.
type Color struct {
	Lo [3]uint8 `json:"lo"`
	Hi [3]uint8 `json:"hi"`
}

// Params are one fight's own: a defence, its time limit, and conditions
// that replace the block's for this fight (a boss is wanted by another
// sign than a quest enemy).
type Params struct {
	Mode      string                `json:"mode,omitempty"`
	WaitHitMS int                   `json:"wait_for_hit_ms,omitempty"`
	TimeoutMS int                   `json:"timeout_ms"`
	Roles     map[string]state.Cond `json:"roles,omitempty"`
}

// condRoles are the roles a condition gives; numberRoles the ones a field.
var (
	condRoles = []string{RoleTarget, RoleWanted, RoleForbidden, RoleTargetChanged, RoleHit, RoleDanger, RoleKill,
		RoleLoot, RoleFoes, RoleExit, RoleFrozen, RoleRejectRange, RoleRejectLoot, RoleRotationOn}
	numberRoles = []string{RoleTargetHP, RoleDistance, RoleSelfHP}
)

// Compile is the engine's profile for one fight, and the condition of
// every role it judges.
func (s Spec) Compile(p Params) (Profile, map[string]state.Cond) {
	conds := maps.Clone(s.Roles)
	if conds == nil {
		conds = map[string]state.Cond{}
	}
	maps.Copy(conds, p.Roles)
	prof := Profile{Acquire: s.Acquire, Face: s.Face, Approach: s.Approach, Rotation: s.Rotation, Evade: s.Evade,
		Deselect: s.Deselect, Loot: s.Loot, Reach: s.Reach, Lead: s.Lead, Move: s.Move, Camera: s.Camera,
		Timing: s.Timing, Mode: p.Mode, WaitHitMS: p.WaitHitMS, TimeoutMS: p.TimeoutMS}
	for _, k := range s.Keys {
		ks := KeySpec{Name: k.Name, Key: k.Key, Phase: k.Phase, HoldMS: k.HoldMS, Release: k.Release,
			MinIntervalMS: k.MinIntervalMS, Slot: k.Slot != nil, When: k.When != nil}
		if k.Slot != nil {
			conds[SlotRole(k.Name)] = *k.Slot
		}
		if k.When != nil {
			conds[WhenRole(k.Name)] = *k.When
		}
		prof.Keys = append(prof.Keys, ks)
	}
	prof.Roles = slices.Sorted(maps.Keys(conds))
	for role := range s.Numbers {
		prof.Roles = append(prof.Roles, role)
	}
	if s.Marker != nil {
		prof.Roles = append(prof.Roles, RoleBearing)
	}
	slices.Sort(prof.Roles)
	return prof, conds
}

// Validate checks the block, and one fight's params, against the recipe's
// state declaration: every condition names declared fields, every number
// is a number, and the profile they compile to is one the engine takes.
func (s Spec) Validate(st state.Spec, p Params) error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf("combat: "+format, a...)) }
	for _, roles := range []map[string]state.Cond{s.Roles, p.Roles} {
		for _, role := range slices.Sorted(maps.Keys(roles)) {
			if !slices.Contains(condRoles, role) {
				bad("role %q is not one a condition gives (%v)", role, condRoles)
				continue
			}
			if err := roles[role].Validate(st); err != nil {
				bad("role %s: %w", role, err)
			}
		}
	}
	for _, role := range slices.Sorted(maps.Keys(s.Numbers)) {
		if !slices.Contains(numberRoles, role) {
			bad("role %q is not a number (%v)", role, numberRoles)
			continue
		}
		f, ok := st.Field(s.Numbers[role])
		if !ok || f.Type != state.TypeNumber && f.Type != state.TypeGauge {
			bad("role %s: %q is not a number or a gauge of the state", role, s.Numbers[role])
		}
	}
	for _, k := range s.Keys {
		for what, c := range map[string]*state.Cond{"slot": k.Slot, "when": k.When} {
			if c == nil {
				continue
			}
			if err := c.Validate(st); err != nil {
				bad("key %q %s: %w", k.Name, what, err)
			}
		}
	}
	if m := s.Marker; m != nil {
		switch {
		case len(m.Boxes) == 0 || m.Min <= 0:
			bad("the marker needs its boxes and the least pixels of a mark")
		case m.HFOVDeg < 20 || m.HFOVDeg > 150:
			bad("the marker needs the camera's hfov_deg, 20-150")
		case m.AimY < 0 || m.AimY >= 1:
			bad("the marker's aim_y is a share of the screen's height, 0-1")
		case m.Color.Hi == [3]uint8{}:
			bad("the marker's colour is not set")
		case m.MaxHeight < 0 || m.MinFill < 0 || m.MinFill > 1:
			bad("the marker's max_height is pixels, its min_fill a share 0-1")
		}
		for i := range 3 {
			if m.Color.Lo[i] > m.Color.Hi[i] {
				bad("the marker's colour: lo %v is above hi %v", m.Color.Lo, m.Color.Hi)
				break
			}
		}
	}
	if g := s.Sight; g != nil {
		switch {
		case g.Model == "" || len(g.Foes) == 0:
			bad("sight needs its model and the classes that are enemies (foes)")
		case g.Conf < 0 || g.Conf >= 1:
			bad("sight's conf is a score, 0-1")
		case s.Marker == nil && (g.HFOVDeg < 20 || g.HFOVDeg > 150):
			bad("sight without a marker needs the camera's hfov_deg, 20-150")
		case g.HFOVDeg != 0 && (g.HFOVDeg < 20 || g.HFOVDeg > 150):
			bad("sight's hfov_deg is 20-150")
		}
	}
	prof, _ := s.Compile(p)
	if err := prof.Validate(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Fields are the state fields a fight reads: what its conditions name and
// its numbers, so that a frame updates only those.
func (s Spec) Fields(p Params) []string {
	_, conds := s.Compile(p)
	var out []string
	add := func(name string) {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	for _, role := range slices.Sorted(maps.Keys(conds)) {
		for _, f := range conds[role].Fields() {
			add(f)
		}
	}
	for _, role := range slices.Sorted(maps.Keys(s.Numbers)) {
		add(s.Numbers[role])
	}
	return out
}

// Keyed are the keys the block presses, for a check against the
// platform's key table.
func (s Spec) Keyed() []string {
	out := []string{s.Acquire.Key, s.Approach.Key, s.Rotation.Key, s.Deselect, s.Loot,
		s.Move.Forward, s.Move.Back, s.Move.Left, s.Move.Right, s.Move.Jump}
	if s.Evade != nil {
		out = append(out, s.Evade.Key)
	}
	if s.Approach.Sprint != nil {
		out = append(out, s.Approach.Sprint.Key)
	}
	for _, k := range s.Keys {
		out = append(out, k.Key)
	}
	return slices.DeleteFunc(out, func(k string) bool { return k == "" })
}
