package fight

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

// melee is a profile like Aion 2's: the game selects an enemy when the
// character attacks and runs the rotation while one key is held; the
// engine faces the target and walks into reach.
func melee() Profile {
	return Profile{
		Roles: []string{RoleTarget, RoleWanted, RoleForbidden, RoleTargetHP, RoleDistance, RoleBearing,
			RoleSelfHP, RoleHit, RoleFoes, RoleKill, RoleLoot, RoleRejectLoot, RoleDanger, RoleFrozen,
			SlotRole("potion"), WhenRole("potion")},
		Acquire:  Acquire{Kind: AcquireOnAttack},
		Face:     Manual,
		Approach: Approach{Kind: Manual},
		Rotation: Rotation{Kind: RotationHold, Key: "F10"},
		Evade:    &Evade{Key: "SHIFT", Release: true},
		Deselect: "ESC", Loot: "F", Reach: 3, Lead: 2,
		Keys:      []KeySpec{{Name: "potion", Key: "X", Phase: KeyAny, Slot: true, When: true, Release: true, MinIntervalMS: 1000}},
		Move:      Move{Forward: "W", Back: "S", Left: "A", Right: "D", Jump: "SPACE"},
		Camera:    Camera{YawPxPerDeg: 7.2},
		TimeoutMS: 120000,
	}
}

func engine(t *testing.T, p Profile) *Engine {
	t.Helper()
	e, err := New(p)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func at(x, y float64) *mob { return &mob{x: x, y: y} }

// polar puts a mob dist away, deg to the right of straight ahead.
func polar(dist, deg float64) *mob {
	return at(dist*math.Sin(deg*math.Pi/180), dist*math.Cos(deg*math.Pi/180))
}

func want(t *testing.T, r Result, outcome, code string) {
	t.Helper()
	if r.Outcome != outcome || r.Code != code {
		t.Fatalf("outcome %q code %q, want %q %q (%+v)", r.Outcome, r.Code, outcome, code, r)
	}
}

func TestKillsAnEnemyAhead(t *testing.T) {
	w := newWorld(at(0, 12))
	r := w.fight(engine(t, melee()), time.Minute)
	want(t, r, OutcomeKilled, "")
	if r.Kills != 1 || r.Seconds > 15 {
		t.Fatalf("kills %d in %.1f s, want 1 within 15 s", r.Kills, r.Seconds)
	}
	if len(w.tapped("F")) == 0 {
		t.Error("the kill was not looted")
	}
	// the character stops in reach; it does not run through its target
	for _, tk := range w.log {
		if tk.dist > 0 && tk.dist < 1.5 {
			t.Fatalf("the character ran to %.1f of its target at %v", tk.dist, tk.at)
		}
	}
	if got := strings.Join(w.phases(), " "); !strings.HasPrefix(got, "acquire") || !strings.Contains(got, "approach engage") {
		t.Errorf("phases %q, want acquire, then approach engage", got)
	}
}

// A target selected off the screen was neither turned to nor walked at
// for 66 s (live, 2026-11-14).
func TestFindsATargetOffTheScreen(t *testing.T) {
	for _, deg := range []float64{110, -110, 180} {
		w := newWorld(polar(9, deg))
		r := w.fight(engine(t, melee()), time.Minute)
		want(t, r, OutcomeKilled, "")
		if r.Seconds > 20 {
			t.Errorf("a target %v degrees aside took %.1f s, want within 20 s", deg, r.Seconds)
		}
	}
}

// Walking in on a target slid it off the frame of a camera that trailed
// it (live, 2026-11-14): once seen, the target stays on the screen, and
// the camera settles on it without swinging past.
func TestHoldsTheTargetOnTheScreenWhileClosing(t *testing.T) {
	w := newWorld(polar(13, 30))
	w.frameLag = 200 * time.Millisecond
	r := w.fight(engine(t, melee()), time.Minute)
	want(t, r, OutcomeKilled, "")
	var from time.Duration = -1
	var seen, all int
	settled := false
	for _, tk := range w.log {
		if w.shownTarget(tk) && from < 0 && tk.seen {
			from = tk.at
		}
		if from < 0 || tk.dist == 0 {
			continue
		}
		all++
		if tk.seen {
			seen++
		}
		aim := math.Abs(tk.out.Trace.AimDeg)
		if tk.out.Trace.Phase == PhaseApproach && aim > 0 && aim < 3 {
			settled = true
		}
		if settled && tk.out.Trace.Phase == PhaseApproach && aim > 15 {
			t.Fatalf("the camera swung %.0f degrees off a target it had settled on, at %v", aim, tk.at)
		}
	}
	if all == 0 || float64(seen)/float64(all) < 0.98 {
		t.Fatalf("the target was on the screen %d of %d ticks", seen, all)
	}
	for _, tk := range w.log {
		if tk.dist > 0 && tk.dist < 1 {
			t.Fatalf("readings 200 ms late: the character ran to %.1f of its target", tk.dist)
		}
	}
}

func (w *world) shownTarget(tk tick) bool { return tk.dist > 0 }

// However late the frames come and however seldom the distance is read,
// the character stops in reach of its target, short of running through
// it, with the target on the screen all the way, and the kill takes no
// longer for it.
func TestClosesInWhateverTheReadingsDelay(t *testing.T) {
	for _, lag := range []time.Duration{100, 200, 300} {
		for _, every := range []time.Duration{125, 300, 1000} {
			w := newWorld(polar(13, 30))
			w.frameLag, w.distEvery = lag*time.Millisecond, every*time.Millisecond
			r := w.fight(engine(t, melee()), time.Minute)
			want(t, r, OutcomeKilled, "")
			seen, all, nearest := 0, 0, math.Inf(1)
			for _, tk := range w.log {
				if tk.dist == 0 {
					continue
				}
				all++
				if tk.seen {
					seen++
				}
				nearest = math.Min(nearest, tk.dist)
			}
			if r.Seconds > 13 || nearest < 0.8 || nearest > w.reach || float64(seen) < 0.98*float64(all) {
				t.Errorf("frames %v late, distance every %v: %.1f s, nearest %.1f, on the screen %d of %d ticks",
					lag*time.Millisecond, every*time.Millisecond, r.Seconds, nearest, seen, all)
			}
		}
	}
}

// Attacking while the target's health does not fall is a fault: a step
// in, then another target, then the fight gives up and says why.
func TestAttackingWithoutDamageGivesUp(t *testing.T) {
	m := at(0, 8)
	m.invulnerable = true
	w := newWorld(m)
	r := w.fight(engine(t, melee()), time.Minute)
	want(t, r, OutcomeFailed, CodeNoDamage)
	if r.Seconds > 25 {
		t.Errorf("gave up after %.1f s, want within 25 s", r.Seconds)
	}
	if len(w.tapped("ESC")) == 0 {
		t.Error("the target was never let go")
	}
}

func TestLeavesAForbiddenTargetAlone(t *testing.T) {
	m := at(0, 4)
	m.forbidden = true
	w := newWorld(m)
	r := w.fight(engine(t, melee()), time.Minute)
	want(t, r, OutcomeNoFight, CodeForbidden)
	if m.hp != 1 {
		t.Errorf("the forbidden target was hit: health %.2f", m.hp)
	}
	if len(w.tapped("ESC")) != 1 {
		t.Errorf("deselected %d times, want once", len(w.tapped("ESC")))
	}
	if w.heldFor("W") > 0 {
		t.Error("the character walked at a forbidden target")
	}
}

func TestAnUnwantedTargetIsFoughtOnlyWhenItHits(t *testing.T) {
	m := at(0, 6)
	m.unwanted = true
	w := newWorld(m)
	want(t, w.fight(engine(t, melee()), time.Minute), OutcomeNoFight, CodeUnwanted)

	m = at(0, 6)
	m.unwanted, m.chase, m.dps = true, true, 0.02
	w = newWorld(m)
	// hit before the fight looks: the recipe's defence starts it so
	w.x, w.y = 0, 4
	w.step(500 * time.Millisecond)
	want(t, w.fight(engine(t, melee()), time.Minute), OutcomeKilled, "")
}

func TestFightsTheNextEnemyInSight(t *testing.T) {
	w := newWorld(at(0, 8), at(2, 16))
	r := w.fight(engine(t, melee()), time.Minute)
	want(t, r, OutcomeKilled, "")
	if r.Kills != 2 {
		t.Fatalf("kills %d, want 2", r.Kills)
	}
}

// After a kill with nothing in sight the fight ends without swinging at
// the air.
func TestEndsQuietlyAfterTheLastKill(t *testing.T) {
	w := newWorld(at(0, 8))
	r := w.fight(engine(t, melee()), time.Minute)
	want(t, r, OutcomeKilled, "")
	var killed time.Duration
	for i, tk := range w.log {
		if i > 0 && tk.dist == 0 && w.log[i-1].dist > 0 {
			killed = tk.at
		}
	}
	if killed == 0 {
		t.Fatal("the target never went")
	}
	// the rotation may be held until the target is seen gone, not after
	for _, tk := range w.log {
		if tk.at > killed+time.Second && slices.Contains(tk.out.Hold, "F10") {
			t.Fatalf("the rotation was held at %v, after the kill at %v", tk.at, killed)
		}
	}
}

func TestATargetThatVanishesIsUnverified(t *testing.T) {
	w := newWorld(at(0, 6))
	w.despawnAt = 0.6
	p := melee()
	p.Roles = slices.DeleteFunc(p.Roles, func(r string) bool { return r == RoleFoes })
	r := w.fight(engine(t, p), time.Minute)
	want(t, r, OutcomeUnverified, "")
	if r.Kills != 0 || r.Unverified != 1 {
		t.Fatalf("kills %d unverified %d, want 0 and 1", r.Kills, r.Unverified)
	}
}

func TestADefenceWaitsForAHit(t *testing.T) {
	p := melee()
	p.Mode, p.WaitHitMS = ModeDefend, 1500
	w := newWorld(at(0, 6))
	r := w.fight(engine(t, p), time.Minute)
	want(t, r, OutcomeNoFight, "")
	for _, tk := range w.log {
		if len(tk.out.Hold) > 0 || len(tk.out.Taps) > 0 || tk.out.DX != 0 {
			t.Fatalf("a defence that was not hit pressed something at %v: %+v", tk.at, tk.out)
		}
	}

	m := at(0, 6)
	m.chase, m.dps = true, 0.02
	w = newWorld(m)
	want(t, w.fight(engine(t, p), time.Minute), OutcomeKilled, "")
}

// The rotation's key is let go before the roll and held again after it.
func TestEvadesWithTheRotationReleased(t *testing.T) {
	w := newWorld(at(0, 4))
	w.dps = 0.05
	w.danger = func(at time.Duration) bool { return at > 4*time.Second && at < 4500*time.Millisecond }
	r := w.fight(engine(t, melee()), time.Minute)
	want(t, r, OutcomeKilled, "")
	rolls := w.tapped("SHIFT")
	if len(rolls) != 1 {
		t.Fatalf("rolled %d times, want once", len(rolls))
	}
	held := func(from, to time.Duration) (some, all bool) {
		all = true
		for _, tk := range w.log {
			if tk.at >= from && tk.at <= to {
				if slices.Contains(tk.out.Hold, "F10") {
					some = true
				} else {
					all = false
				}
			}
		}
		return
	}
	if some, _ := held(rolls[0]-70*time.Millisecond, rolls[0]+300*time.Millisecond); some {
		t.Error("the rotation was held around the roll")
	}
	if _, all := held(rolls[0]-time.Second, rolls[0]-200*time.Millisecond); !all {
		t.Error("the rotation was not held before the danger")
	}
	if _, all := held(rolls[0]+600*time.Millisecond, rolls[0]+time.Second); !all {
		t.Error("the rotation was not held again after the roll")
	}
}

func TestPressesNothingOnAnUnreadScreen(t *testing.T) {
	w := newWorld(at(0, 6))
	w.unread = func(time.Duration) bool { return true }
	w.capture()
	w.shown = w.queue[len(w.queue)-1]
	r := w.fight(engine(t, melee()), 10*time.Second)
	want(t, r, OutcomeFailed, CodeTargetUnknown)
	for _, tk := range w.log {
		if len(tk.out.Hold) > 0 || len(tk.out.Taps) > 0 || tk.out.DX != 0 {
			t.Fatalf("pressed on an unread screen at %v: %+v", tk.at, tk.out)
		}
	}
}

// A cutscene stops the fight's clock: the time it takes is not time spent
// attacking without damage.
func TestACutsceneStopsTheClock(t *testing.T) {
	w := newWorld(at(0, 4))
	w.dps = 0.05
	w.frozen = func(at time.Duration) bool { return at > 3*time.Second && at < 9*time.Second }
	r := w.fight(engine(t, melee()), time.Minute)
	want(t, r, OutcomeKilled, "")
	for _, tk := range w.log {
		if tk.out.Trace.Phase == PhaseFrozen && (len(tk.out.Hold) > 0 || len(tk.out.Taps) > 0) {
			t.Fatalf("pressed during the cutscene at %v", tk.at)
		}
		if tk.out.Trace.Rounds > 0 {
			t.Fatalf("the cutscene counted as attacking without damage, at %v", tk.at)
		}
	}
}

func TestDrinksAPotionWhenItsSlotIsReady(t *testing.T) {
	m := at(0, 4)
	m.dps, m.chase = 0.2, true
	w := newWorld(m)
	w.dps = 0.1
	r := w.fight(engine(t, melee()), time.Minute)
	want(t, r, OutcomeKilled, "")
	drinks := w.tapped("X")
	if len(drinks) == 0 {
		t.Fatal("no potion below 40% health")
	}
	for i := 1; i < len(drinks); i++ {
		if drinks[i]-drinks[i-1] < 3*time.Second {
			t.Errorf("potions %v apart: pressed while the slot cooled down", drinks[i]-drinks[i-1])
		}
	}
	if r.Keys["potion"][KeyOK] != len(drinks) {
		t.Errorf("potion results %v for %d presses, want all ok", r.Keys["potion"], len(drinks))
	}
	for _, tk := range w.log {
		if tk.at == drinks[0] && slices.Contains(tk.out.Hold, "F10") {
			t.Error("the rotation was held while the potion was pressed")
		}
	}
}

func TestAnUnreadSlotIsNotPressed(t *testing.T) {
	m := at(0, 4)
	m.dps, m.chase = 0.1, true
	w := newWorld(m)
	w.slotUnread = true
	w.fight(engine(t, melee()), 20*time.Second)
	if n := len(w.tapped("X")); n != 0 {
		t.Fatalf("pressed the potion %d times on a slot it could not read", n)
	}
}

// A wall between the character and its target: it unsticks a rung at a
// time and then gives the target up.
func TestAWallMakesTheTargetUnreachable(t *testing.T) {
	w := newWorld(at(0, 12))
	w.blocked = func(x, y float64) bool { return y > 5 && y < 6 }
	r := w.fight(engine(t, melee()), time.Minute)
	want(t, r, OutcomeFailed, CodeUnreachable)
	if r.Seconds < 15 || r.Seconds > 30 {
		t.Errorf("gave up after %.1f s, want about 20", r.Seconds)
	}
	if len(w.tapped("SPACE")) == 0 || w.heldFor("A") == 0 || w.heldFor("D") == 0 || w.heldFor("S") == 0 {
		t.Errorf("unsticking: jumps %d, left %v, right %v, back %v", len(w.tapped("SPACE")),
			w.heldFor("A"), w.heldFor("D"), w.heldFor("S"))
	}
}

func TestNoEnemyIsNoFight(t *testing.T) {
	w := newWorld()
	r := w.fight(engine(t, melee()), time.Minute)
	want(t, r, OutcomeNoFight, CodeNoTarget)
	if r.Seconds > 8 {
		t.Errorf("looked for %.1f s, want a few tries", r.Seconds)
	}
}

// A game with a select key passes over a target it must not fight.
func TestASelectKeyPassesOverAForbiddenTarget(t *testing.T) {
	trap := at(0, 3)
	trap.forbidden = true
	w := newWorld(trap, at(1, 9))
	w.autoLock = false
	p := melee()
	p.Acquire = Acquire{Kind: AcquireKey, Key: "TAB"}
	r := w.fight(engine(t, p), time.Minute)
	want(t, r, OutcomeKilled, "")
	if trap.hp != 1 {
		t.Errorf("the trap was hit: health %.2f", trap.hp)
	}
}

// A game that walks the character in itself and has no distance to read:
// the engine holds the key and lets the game do it.
func TestAGameThatApproachesByItself(t *testing.T) {
	w := newWorld(at(3, 11))
	w.autoApproach, w.arc = true, 360
	p := melee()
	p.Face, p.Approach = Auto, Approach{Kind: Auto}
	p.Roles = slices.DeleteFunc(p.Roles, func(r string) bool { return r == RoleBearing || r == RoleDistance })
	p.Reach, p.Lead = 0, 0
	r := w.fight(engine(t, p), time.Minute)
	want(t, r, OutcomeKilled, "")
	if w.heldFor("W") > 0 {
		t.Error("the engine walked where the game does")
	}
	for _, tk := range w.log {
		if tk.out.DX != 0 {
			t.Fatal("the engine turned the camera where the game faces the target")
		}
	}
}

// The engine's own rotation: the profile's keys in their order.
func TestPressesItsOwnKeysWhereTheGameHasNoMacro(t *testing.T) {
	w := newWorld(at(0, 5))
	w.autoLock = false
	p := melee()
	p.Acquire = Acquire{Kind: AcquireKey, Key: "TAB"}
	p.Rotation = Rotation{Kind: RotationKeys}
	p.Roles = append(p.Roles, SlotRole("strike"))
	p.Keys = append(p.Keys, KeySpec{Name: "strike", Key: "F10", Phase: KeyEngage, Slot: true, HoldMS: 400, MinIntervalMS: 500})
	r := w.fight(engine(t, p), time.Minute)
	want(t, r, OutcomeKilled, "")
	n := len(w.tapped("F10"))
	if n < 5 || r.Keys["strike"][KeyOK] < n-1 {
		t.Fatalf("pressed its key %d times with results %v, want every press confirmed", n, r.Keys["strike"])
	}
	if w.heldFor("F10") > 0 {
		t.Error("held a key of its own rotation")
	}
}

func TestProfileValidation(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*Profile)
		want string
	}{
		"no target role":   {func(p *Profile) { p.Roles = p.Roles[1:] }, RoleTarget},
		"no bearing":       {func(p *Profile) { p.Camera.YawPxPerDeg = 0 }, "yaw gain"},
		"hold without key": {func(p *Profile) { p.Rotation.Key = "" }, "needs its key"},
		"undeclared slot":  {func(p *Profile) { p.Keys[0].Name = "elixir" }, "does not declare"},
		"rotation in keys": {func(p *Profile) { p.Keys[0].Key = "F10" }, "held key"},
		"no reach":         {func(p *Profile) { p.Reach = 0 }, "reach"},
		"no timeout":       {func(p *Profile) { p.TimeoutMS = 0 }, "timeout_ms"},
		"defence":          {func(p *Profile) { p.Mode = ModeDefend }, "wait_hit_ms"},
		"unknown acquire":  {func(p *Profile) { p.Acquire.Kind = "crosshair" }, "unknown kind"},
	} {
		p := melee()
		tc.edit(&p)
		if _, err := New(p); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want one naming %q", name, err, tc.want)
		}
	}
	if _, err := New(melee()); err != nil {
		t.Errorf("the melee profile: %v", err)
	}
}
