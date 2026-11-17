package fight

import (
	"math"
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

// A target the screen does not show (behind the character, or hidden
// where the character's own bar is ignored) is not looked for: the game
// turns the character, and the camera stays where it is.
func TestTheFollowingCameraDoesNotLookAround(t *testing.T) {
	w := newWorld(polar(6, 150))
	w.autoApproach, w.arc = true, 360
	r := w.fight(engine(t, gameDriven(true)), time.Minute)
	want(t, r, OutcomeKilled, "")
	for _, tk := range w.log {
		if tk.seen {
			t.Fatalf("the target came into sight at %v; the test wants it behind the camera", tk.at)
		}
		if tk.out.DX != 0 || tk.out.DY != 0 {
			t.Fatalf("the camera turned at %v with the target out of sight", tk.at)
		}
	}
}
