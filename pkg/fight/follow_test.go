package fight

import (
	"math"
	"slices"
	"testing"
	"time"
)

// gameDriven is Aion 2's profile since 2026-11-17: the game selects, walks
// in and turns the character while the macro is held.
func gameDriven(follow bool) Profile {
	p := melee()
	p.Face, p.Approach = Auto, Approach{Kind: Auto}
	p.Camera.Follow = follow
	return p
}

// The game walks the character to a target off to one side; the camera,
// left alone, keeps looking ahead and the target stays off centre. With
// follow, the camera turns smoothly at it and holds it near the centre,
// as a player watches what they fight (the owner's wish, 2026-11-17),
// while the game still does the walking: the engine holds no move key.
func TestTheCameraFollowsATargetTheGameWalksTo(t *testing.T) {
	aside := func(follow bool) (float64, *world, Result) {
		w := newWorld(polar(12, 30))
		w.autoApproach, w.arc = true, 360
		r := w.fight(engine(t, gameDriven(follow)), time.Minute)
		var worst float64
		for _, tk := range w.log {
			if tk.out.Trace.Phase == PhaseEngage && tk.dist > 0 {
				worst = math.Max(worst, math.Abs(tk.yaw))
			}
		}
		return worst, w, r
	}
	still, _, r := aside(false)
	want(t, r, OutcomeKilled, "")
	if still < 20 {
		t.Fatalf("without follow the target sat %.0f degrees aside; the test's target is not off centre", still)
	}
	followed, w, r := aside(true)
	want(t, r, OutcomeKilled, "")
	if followed > 8 {
		t.Fatalf("with follow the target sat up to %.0f degrees aside while engaged, want within 8", followed)
	}
	for _, tk := range w.log {
		for _, k := range tk.out.Hold {
			if k != "F10" {
				t.Fatalf("held %s at %v: the game walks", k, tk.at)
			}
		}
	}
}

// An enemy beyond the reach of the game's selection on attack (live,
// 2026-11-17: the macro swung at the air with monsters 10 m off): Tab
// selects it, the macro held walks the character there, the camera
// follows. Nothing is swung before a target is selected.
func TestTabSelectsAnEnemyTheAttackDoesNotReach(t *testing.T) {
	w := newWorld(polar(12, 25))
	w.autoLock, w.autoApproach, w.arc = false, true, 360
	p := gameDriven(true)
	p.Acquire = Acquire{Kind: AcquireKey, Key: "TAB", LookDeg: 90}
	r := w.fight(engine(t, p), time.Minute)
	want(t, r, OutcomeKilled, "")
	tabbed := false
	for _, tk := range w.log {
		for _, tap := range tk.out.Taps {
			tabbed = tabbed || tap.Key == "TAB"
		}
		if !tabbed && len(tk.out.Hold) > 0 {
			t.Fatalf("held %v at %v before any Tab", tk.out.Hold, tk.at)
		}
	}
	if !tabbed {
		t.Fatal("no Tab")
	}
}

// Nothing in front (live, 2026-11-17: the look waited for three Tabs, then
// turned slowly at an even rate, with a jolt at each end). One Tab that
// selects nothing, then the camera eases into a quick turn and out of it,
// and the next Tab finds the enemy that was behind.
func TestLooksRoundQuicklyAndSmoothly(t *testing.T) {
	w := newWorld(polar(10, 100))
	w.autoLock, w.autoApproach, w.arc, w.tabInView = false, true, 360, true
	p := gameDriven(true)
	p.Acquire = Acquire{Kind: AcquireKey, Key: "TAB", Tries: 1, LookDeg: 90}
	p.Camera.LookDegPerS = 240
	p.Timing.SelectEveryMS = 700
	r := w.fight(engine(t, p), time.Minute)
	want(t, r, OutcomeKilled, "")
	var turns []int // DX of each tick of the first look
	first := time.Duration(-1)
	for _, tk := range w.log {
		if tk.out.DX == 0 {
			if len(turns) > 0 {
				break
			}
			continue
		}
		if first < 0 {
			first = tk.at
		}
		turns = append(turns, tk.out.DX)
	}
	if first < 0 || first > 1500*time.Millisecond {
		t.Fatalf("the first look began at %v, want within 1.5 s", first)
	}
	if len(turns) < 10 {
		t.Fatalf("the look took %d ticks: %v", len(turns), turns)
	}
	top := 0
	for _, dx := range turns {
		top = max(top, abs(dx))
	}
	if abs(turns[0]) > top/3 || abs(turns[len(turns)-1]) > top/3 {
		t.Fatalf("the look starts at %d and ends at %d px a tick, its top %d: no easing in and out", turns[0], turns[len(turns)-1], top)
	}
	if took := time.Duration(len(turns)) * 10 * time.Millisecond; took > 700*time.Millisecond {
		t.Fatalf("a 90 degree look took %v, want within 0.7 s", took)
	}
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// Aion 2 since the owner's wish of 2026-11-17: Tab selects, the camera
// turns at the target and W walks the character in while it is ahead, the
// macro starts near the reach and the game turns the character there.
func TestWalksInWithTheCameraOnTheTarget(t *testing.T) {
	w := newWorld(polar(14, 35))
	w.autoLock, w.arc, w.tabInView = false, 360, true
	p := gameDriven(true)
	p.Approach = Approach{Kind: Manual}
	p.Acquire = Acquire{Kind: AcquireKey, Key: "TAB", Tries: 1, LookDeg: 90}
	p.Reach, p.Lead = 3, 2
	r := w.fight(engine(t, p), time.Minute)
	want(t, r, OutcomeKilled, "")
	walked := false
	for _, tk := range w.log {
		held := func(k string) bool { return slices.Contains(tk.out.Hold, k) }
		if held("W") {
			walked = true
			if math.Abs(tk.yaw) > 25 {
				t.Fatalf("walked with the target %.0f degrees aside at %v", tk.yaw, tk.at)
			}
		}
		if held("F10") && tk.dist > p.Reach+p.Lead+1.5 {
			t.Fatalf("the macro held %.1f from the target at %v", tk.dist, tk.at)
		}
	}
	if !walked {
		t.Fatal("never walked: the game was left to walk")
	}
}

// Only a far enemy in front, one not to fight, and a near one behind (live,
// 2026-11-17: the fight let the far one go and ended, the next took it
// again, and the camera never turned): the far one is let go, the camera
// turns, Tab finds the one behind.
func TestTurnsRoundPastAFarEnemyAhead(t *testing.T) {
	far := polar(28, 5)
	far.unwanted = true
	w := newWorld(far, polar(8, 100))
	w.autoLock, w.arc, w.tabInView, w.lockRange = false, 360, true, 40
	p := gameDriven(true)
	p.Approach = Approach{Kind: Manual, Key: "F10"}
	p.Acquire = Acquire{Kind: AcquireKey, Key: "TAB", Tries: 1, LookDeg: 90}
	p.Camera.LookDegPerS = 240
	p.Reach, p.Lead = 3, 2
	p.Timing.SelectEveryMS = 700
	r := w.fight(engine(t, p), time.Minute)
	want(t, r, OutcomeKilled, "")
	if r.Kills != 1 || !slices.Contains(w.mobs, far) {
		t.Fatalf("kills %d, the far one still there %v: want the one behind killed", r.Kills, slices.Contains(w.mobs, far))
	}
}

// A fight that keeps finding enemies until its time limit fought (live,
// 2026-11-17: 15 kills in 120 s ended as a failure, and the farm stopped):
// its kills stand, the limit is the reason beside them. One that killed
// nothing by its limit failed.
func TestATimeLimitAfterKillsIsNoFailure(t *testing.T) {
	var mobs []*mob
	for i := range 12 {
		mobs = append(mobs, polar(4+float64(i%4), float64(i*30)))
	}
	w := newWorld(mobs...)
	w.autoLock, w.arc, w.tabInView = false, 360, true
	p := gameDriven(true)
	p.Approach = Approach{Kind: Manual, Key: "F10"}
	p.Acquire = Acquire{Kind: AcquireKey, Key: "TAB", Tries: 1, LookDeg: 90}
	p.Reach, p.Lead = 3, 2
	p.TimeoutMS = 12000
	// as Aion 2's block: no fact of enemies still in sight
	p.Roles = slices.DeleteFunc(slices.Clone(p.Roles), func(r string) bool { return r == RoleFoes })
	r := w.fight(engine(t, p), time.Minute)
	if r.Kills == 0 || len(w.mobs) == 0 {
		t.Fatalf("kills %d, %d left: the test wants the limit reached mid-farm", r.Kills, len(w.mobs))
	}
	want(t, r, OutcomeKilled, CodeTimeout)

	w = newWorld(polar(6, 0))
	w.autoLock, w.arc = false, 360
	w.mobs[0].invulnerable = true
	p.TimeoutMS = 2500
	want(t, w.fight(engine(t, p), time.Minute), OutcomeFailed, CodeTimeout)
}

// The camera turns at a target in one smooth motion when the engine's lag
// guess is short of the real lag: frames 20 a second, shown 100 ms late.
// The default 150 ms, longer than a fight's frames came live (2026-11-18),
// took commands already on the screen for ones still to come: the turn
// stopped 10 degrees short and crept the rest a pixel at a time.
func TestTheCameraSettlesWithoutStalling(t *testing.T) {
	m := polar(25, 25)
	m.invulnerable = true
	w := newWorld(m)
	w.target = m
	w.autoLock, w.arc = false, 360
	w.frameEvery, w.frameLag = 50*time.Millisecond, 100*time.Millisecond
	p := gameDriven(true)
	p.Approach = Approach{Kind: Manual, Key: "F10"}
	p.Acquire = Acquire{Kind: AcquireKey, Key: "TAB", Tries: 1, LookDeg: 90}
	p.Reach, p.Lead = 1, 0
	p.Camera.LagMS = 40
	w.fight(engine(t, p), 2*time.Second)
	settle, stalls, started := time.Duration(-1), 0, false
	for _, tk := range w.log {
		started = started || tk.out.DX != 0
		if !started || settle >= 0 {
			continue
		}
		if math.Abs(tk.yaw) <= 3 {
			settle = tk.at
		} else if tk.out.DX == 0 {
			stalls++
		}
	}
	if settle < 0 || settle > time.Second || stalls > 2 {
		t.Fatalf("settled within 3 degrees at %v with %d ticks of no turn: want within 1 s, no stall", settle, stalls)
	}
}

// A target whose mark the engine cannot find (live, 2026-11-17: a
// watchstone's plate has no health bar, and the approach looked for it in
// circles until it gave the target up): the approach's key is held and
// the game walks there; the camera does not go round in circles: one look
// round for it at most (2026-11-20: a following camera looks for a target
// off the screen).
func TestAMarklessTargetIsWalkedToByTheGame(t *testing.T) {
	m := polar(14, 20)
	m.noMark = true
	w := newWorld(m)
	w.autoLock, w.autoApproach, w.arc, w.tabInView = false, true, 360, true
	p := gameDriven(true)
	p.Approach = Approach{Kind: Manual, Key: "F10"}
	p.Acquire = Acquire{Kind: AcquireKey, Key: "TAB", Tries: 1, LookDeg: 90}
	p.Reach, p.Lead = 3, 2
	p.Timing.LostMS = 1000
	r := w.fight(engine(t, p), time.Minute)
	want(t, r, OutcomeKilled, "")
	turned := 0
	for _, tk := range w.log {
		turned += abs(tk.out.DX)
		if slices.Contains(tk.out.Hold, "W") {
			t.Fatalf("W held at %v with no mark to walk at", tk.at)
		}
	}
	if float64(turned) > 360*7.2+8 {
		t.Fatalf("the camera turned %d px looking for a target it was walked to, more than one turn", turned)
	}
}

// A target selected behind the camera (live, 2026-11-20: Tab took an
// enemy behind, the game walked the character there and the camera kept
// looking at nothing; the owner: "the camera does not lock on"). Left
// alone the camera never shows it. Following, the camera looks round
// toward it in one smooth turn once it has been out of sight a while,
// and holds it on the screen through the fight; the game still walks.
func TestTheFollowingCameraFindsATargetBehind(t *testing.T) {
	behind := func(follow bool) (*world, Result) {
		w := newWorld(polar(12, 150))
		w.autoApproach, w.arc = true, 360
		return w, w.fight(engine(t, gameDriven(follow)), time.Minute)
	}
	w, r := behind(false)
	want(t, r, OutcomeKilled, "")
	for _, tk := range w.log {
		if tk.seen {
			t.Fatalf("without follow the target came into sight at %v; the test wants it behind", tk.at)
		}
	}
	w, r = behind(true)
	want(t, r, OutcomeKilled, "")
	found := time.Duration(-1)
	var engaged, aside int
	for _, tk := range w.log {
		if found < 0 && tk.seen {
			found = tk.at
		}
		if math.Abs(float64(tk.out.DX)) > 0.05*120*7.2+1 {
			t.Fatalf("a jump of %d pixels at %v", tk.out.DX, tk.at)
		}
		for _, k := range tk.out.Hold {
			if k != "F10" {
				t.Fatalf("held %s at %v: the game walks", k, tk.at)
			}
		}
		if tk.out.Trace.Phase == PhaseEngage && tk.dist > 0 {
			engaged++
			if !tk.seen {
				aside++
			}
		}
	}
	if found < 0 || found > 3*time.Second {
		t.Fatalf("the target came into sight at %v, want within 3 s", found)
	}
	if engaged == 0 || aside*10 > engaged {
		t.Fatalf("out of sight on %d of %d engaged ticks, want at most a tenth", aside, engaged)
	}
}
