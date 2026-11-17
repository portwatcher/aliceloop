package fight

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/state"
)

// a state like a recipe's, and a combat block over it

const gameState = `{
  "readings": [
    {"name": "tbar", "node": "Tgt.Bar", "kind": "presence"},
    {"name": "tname", "node": "Tgt.Name", "kind": "text"},
    {"name": "thp", "node": "Tgt.HP", "kind": "text"},
    {"name": "tdist", "node": "Tgt.Dist", "kind": "text"},
    {"name": "hp", "node": "Hp", "kind": "text"}],
  "fields": [
    {"name": "target.present", "type": "bool", "from": "tbar"},
    {"name": "target.name", "type": "text", "from": "tname", "estimate": {"hold_ms": 1500}},
    {"name": "target.class", "type": "enum", "from": "tname", "default": "enemy",
     "map": [{"match": "Trap", "value": "trap"}], "estimate": {"hold_ms": 1500}},
    {"name": "target.hp", "type": "gauge", "from": "thp", "estimate": {"hold_ms": 1500}, "invalidate_on": ["target.present"]},
    {"name": "target.distance", "type": "number", "from": "tdist", "estimate": {"hold_ms": 1500}, "invalidate_on": ["target.present"]},
    {"name": "self.hp", "type": "gauge", "from": "hp", "estimate": {"hold_ms": 3000}}]}`

const gameCombat = `{
  "roles": {
    "target.present": {"field": "target.present", "is": true},
    "target.forbidden": {"field": "target.class", "eq": "trap"},
    "target.wanted": {"field": "target.class", "eq": "enemy"},
    "self.hit": {"field": "self.hp", "falling_ms": 3000}},
  "numbers": {"target.hp": "target.hp", "target.distance": "target.distance", "self.hp": "self.hp"},
  "acquire": {"kind": "on_attack"}, "face": "auto", "approach": {"kind": "auto"},
  "rotation": {"kind": "hold", "key": "F10"}, "deselect": "ESC", "reach": 3,
  "keys": [{"name": "potion", "key": "X", "phase": "any", "min_interval_ms": 3000,
            "when": {"field": "self.hp", "max_ratio": 0.4}}],
  "move": {"forward": "W"}, "camera": {}}`

func decode[T any](t *testing.T, js string) T {
	t.Helper()
	var v T
	dec := json.NewDecoder(strings.NewReader(js))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

type screen map[string]node.Observation

func (s screen) Observe(name string) (node.Observation, error) { return s[name], nil }

func text(s string) node.Observation {
	return node.Observation{Hit: true, Boxes: []node.Box{{Text: s}}}
}

func TestACombatBlockIsCheckedAgainstTheState(t *testing.T) {
	st := decode[state.Spec](t, gameState)
	if err := st.Validate(nil); err != nil {
		t.Fatal(err)
	}
	p := Params{TimeoutMS: 60000}
	spec := decode[Spec](t, gameCombat)
	if err := spec.Validate(st, p); err != nil {
		t.Fatalf("the block: %v", err)
	}
	prof, conds := spec.Compile(p)
	for _, role := range []string{RoleTarget, RoleWanted, RoleForbidden, RoleHit, RoleTargetHP, RoleDistance, RoleSelfHP, WhenRole("potion")} {
		if !slices.Contains(prof.Roles, role) {
			t.Errorf("the profile lacks role %s: %v", role, prof.Roles)
		}
	}
	if _, ok := conds[WhenRole("potion")]; !ok || !prof.Keys[0].When || prof.Keys[0].Slot {
		t.Errorf("the potion's condition: %+v", prof.Keys[0])
	}
	if got := spec.Fields(p); !slices.Contains(got, "target.class") || !slices.Contains(got, "target.distance") || !slices.Contains(got, "self.hp") {
		t.Errorf("fields %v", got)
	}
	if got := spec.Keyed(); !slices.Contains(got, "F10") || !slices.Contains(got, "X") || !slices.Contains(got, "ESC") {
		t.Errorf("keys %v", got)
	}

	for name, tc := range map[string]struct {
		edit func(*Spec, *Params)
		want string
	}{
		"an unknown role": {func(s *Spec, _ *Params) { s.Roles["target.angry"] = s.Roles[RoleTarget] }, "target.angry"},
		"an undeclared field": {func(s *Spec, _ *Params) {
			s.Roles[RoleWanted] = decode[state.Cond](t, `{"field": "target.kind", "eq": "enemy"}`)
		}, "target.kind"},
		"a text as a number":  {func(s *Spec, _ *Params) { s.Numbers[RoleDistance] = "target.name" }, "not a number"},
		"a number as a role":  {func(s *Spec, _ *Params) { s.Numbers[RoleTarget] = "target.hp" }, "is not a number"},
		"a fight's own roles": {func(_ *Spec, p *Params) { p.Roles = map[string]state.Cond{"boss": {}} }, "boss"},
		"no timeout":          {func(_ *Spec, p *Params) { p.TimeoutMS = 0 }, "timeout_ms"},
		"a marker without its view": {func(s *Spec, _ *Params) {
			s.Marker = &Marker{Boxes: [][4]int{{0, 0, 10, 10}}, Min: 5, Color: Color{Hi: [3]uint8{255, 0, 0}}}
		}, "hfov_deg"},
	} {
		s, p := decode[Spec](t, gameCombat), Params{TimeoutMS: 60000}
		tc.edit(&s, &p)
		if err := s.Validate(st, p); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want one naming %q", name, err, tc.want)
		}
	}
}

// A fight's own condition replaces the block's for that fight.
func TestAFightReplacesARole(t *testing.T) {
	spec := decode[Spec](t, gameCombat)
	boss := decode[state.Cond](t, `{"field": "target.name", "matches": "Guardian"}`)
	_, conds := spec.Compile(Params{TimeoutMS: 1, Roles: map[string]state.Cond{RoleWanted: boss}})
	if conds[RoleWanted].Matches != "Guardian" {
		t.Fatalf("wanted is %+v", conds[RoleWanted])
	}
	if _, conds := spec.Compile(Params{TimeoutMS: 1}); conds[RoleWanted].Matches != "" {
		t.Fatal("the block's own condition changed")
	}
}

// The engine fights from a recipe's state: an enemy selected by
// attacking, its health read falling, and gone at next to nothing.
func TestFightsFromTheState(t *testing.T) {
	st := decode[state.Spec](t, gameState)
	store := state.NewStore(st)
	spec := decode[Spec](t, gameCombat)
	p := Params{TimeoutMS: 60000}
	prof, conds := spec.Compile(p)
	e := engine(t, prof)
	facts := NewStateFacts(store, conds, spec.Numbers)

	now := time.Unix(2000, 0)
	var key uint64
	var held []time.Duration
	hp := 900.0
	for step := 0; step < 3000; step++ {
		since := time.Duration(step) * 10 * time.Millisecond
		if step%10 == 0 { // a frame every 100 ms
			scr := screen{"Hp": text("919/919")}
			switch {
			case since < 500*time.Millisecond: // nothing selected yet
			case hp > 0:
				scr["Tgt.Bar"], scr["Tgt.Name"] = node.Observation{Hit: true}, text("Kerubar")
				scr["Tgt.HP"], scr["Tgt.Dist"] = text(strconv.Itoa(int(hp))+"/900"), text("2m")
			}
			key++
			store.Update(now, key, scr)
			facts.Frame(now)
		}
		out := e.Tick(now, facts.At(now))
		if slices.Contains(out.Hold, "F10") {
			held = append(held, since)
			if since > 500*time.Millisecond && hp > 0 {
				hp -= 3 // the blows land while the macro's key is held
			}
		}
		if out.Done {
			if out.Result.Outcome != OutcomeKilled || out.Result.Kills != 1 {
				t.Fatalf("result %+v", out.Result)
			}
			if len(held) == 0 || held[0] != 0 {
				t.Errorf("the rotation was first held at %v, want from the start (it selects the target)", held)
			}
			return
		}
		now = now.Add(10 * time.Millisecond)
	}
	t.Fatal("the fight did not end")
}

// Facts older than the last frame allows are not known, whatever the
// state still holds.
func TestStateFactsGoUnknownWithoutAFrame(t *testing.T) {
	st := decode[state.Spec](t, gameState)
	store := state.NewStore(st)
	spec := decode[Spec](t, gameCombat)
	_, conds := spec.Compile(Params{TimeoutMS: 1})
	facts := NewStateFacts(store, conds, spec.Numbers)
	now := time.Unix(2000, 0)
	store.Update(now, 1, screen{"Tgt.Bar": {Hit: true}, "Tgt.Name": text("Kerubar"), "Tgt.HP": text("450/900"), "Tgt.Dist": text("7m"), "Hp": text("919/919")})

	if got := facts.At(now).Holds(RoleTarget); got != state.Unknown {
		t.Fatalf("before any frame: %v", got)
	}
	facts.Frame(now)
	f := facts.At(now.Add(100 * time.Millisecond))
	if got := f.Holds(RoleTarget); got != state.True {
		t.Fatalf("target %v", got)
	}
	if v, at, ok := f.Number(RoleTargetHP); !ok || v != 0.5 || !at.Equal(now) {
		t.Fatalf("the target's health %v at %v known %v, want the gauge's share", v, at, ok)
	}
	if v, _, ok := f.Number(RoleDistance); !ok || v != 7 {
		t.Fatalf("distance %v known %v", v, ok)
	}
	if got := f.Holds(RoleDanger); got != state.Unknown {
		t.Fatalf("a role the block does not give: %v", got)
	}
	facts.SetBearing(4, -1, now, true)
	if yaw, pitch, _, ok := f.Bearing(); !ok || yaw != 4 || pitch != -1 {
		t.Fatalf("bearing %v %v %v", yaw, pitch, ok)
	}
	f = facts.At(now.Add(StaleFrame + time.Millisecond))
	if got := f.Holds(RoleTarget); got != state.Unknown {
		t.Fatalf("after %v without a frame: %v", StaleFrame, got)
	}
	if _, _, ok := f.Number(RoleDistance); ok {
		t.Fatal("a number without a recent frame is known")
	}
	if _, _, _, ok := f.Bearing(); ok {
		t.Fatal("a bearing without a recent frame is known")
	}
	// a game whose frame takes long to read keeps its facts longer
	// (timing.stale_ms), and no longer than that
	facts.SetStale(time.Second)
	if got := facts.At(now.Add(900 * time.Millisecond)).Holds(RoleTarget); got != state.True {
		t.Fatalf("0.9 s after a frame with stale_ms 1000: %v", got)
	}
	if got := facts.At(now.Add(1100 * time.Millisecond)).Holds(RoleTarget); got != state.Unknown {
		t.Fatalf("1.1 s after a frame with stale_ms 1000: %v", got)
	}
	// a frame that misses the mark keeps the last place seen for a moment,
	// and no longer (live, 2026-11-18: every miss stopped the camera)
	facts.Frame(now.Add(2 * time.Second))
	facts.SetBearing(6, 0, now.Add(2*time.Second), true)
	facts.SetBearing(0, 0, now.Add(2100*time.Millisecond), false)
	if yaw, _, at, ok := facts.At(now.Add(2150 * time.Millisecond)).Bearing(); !ok || yaw != 6 || !at.Equal(now.Add(2*time.Second)) {
		t.Fatalf("after one missed frame: bearing %v at %v ok %v, want the last seen", yaw, at, ok)
	}
	facts.Frame(now.Add(2500 * time.Millisecond))
	facts.SetBearing(0, 0, now.Add(2500*time.Millisecond), false)
	if _, _, _, ok := facts.At(now.Add(2550 * time.Millisecond)).Bearing(); ok {
		t.Fatal("half a second of missed frames still gives a bearing")
	}
}
