package fight

import (
	"math"
	"slices"
	"testing"
	"time"
)

// A target 40 m off, walked to by the game (the owner, 2026-11-20: rush at
// the monster, sprinting with Shift at times). Shift is held while the
// target is far, a second at least each time (a short press is the game's
// evasion), no longer than the stamina lasts, and never near the target
// or outside the approach.
func TestSprintsNowAndThenWhileTheTargetIsFar(t *testing.T) {
	w := newWorld(polar(40, 5))
	w.autoApproach, w.arc, w.lockRange = true, 360, 50
	w.speed = 2.5 // slow enough for the stamina to run out on the way
	p := gameDriven(true)
	p.Approach.Sprint = &Sprint{Key: "SHIFT"}
	r := w.fight(engine(t, p), 2*time.Minute)
	want(t, r, OutcomeKilled, "")
	var runs []time.Duration
	var from time.Duration = -1
	for _, tk := range w.log {
		held := slices.Contains(tk.out.Hold, "SHIFT")
		if held && tk.out.Trace.Phase != PhaseApproach {
			t.Fatalf("Shift held in %s at %v", tk.out.Trace.Phase, tk.at)
		}
		if held && tk.dist < 6 { // it stops at 8 by the reading, which comes late and whole
			t.Fatalf("Shift held %.1f m from the target at %v", tk.dist, tk.at)
		}
		switch {
		case held && from < 0:
			from = tk.at
		case !held && from >= 0:
			runs, from = append(runs, tk.at-from), -1
		}
	}
	if len(runs) < 2 {
		t.Fatalf("runs %v: want a run, a rest and another on the way", runs)
	}
	for _, d := range runs {
		if d < time.Second-20*time.Millisecond || d > 4*time.Second+50*time.Millisecond {
			t.Fatalf("a run of %v: want 1 s at least, the stamina's 4 s at most (runs %v)", d, runs)
		}
	}
}

// A sprint without its key is refused.
func TestASprintNeedsItsKey(t *testing.T) {
	p := gameDriven(true)
	p.Approach.Sprint = &Sprint{}
	if _, err := New(p); err == nil {
		t.Fatal("a sprint without a key was taken")
	}
}

// The straight walk at a target is blocked (live, 2026-11-20: against a
// fallen trunk, the target 30 m behind it): once it has made no progress
// for a while the game's own walk on the approach's key takes over for
// that target, where the fight used to jump and side-step.
func TestABlockedWalkLeavesTheWayToTheGame(t *testing.T) {
	w := newWorld(polar(14, 0))
	w.autoLock, w.arc, w.tabInView = false, 360, true
	w.blocked = func(x, y float64) bool { return y > 5 && y < 6 && math.Abs(x) < 30 }
	p := gameDriven(true)
	p.Approach = Approach{Kind: Manual, Key: "F10"}
	p.Acquire = Acquire{Kind: AcquireKey, Key: "TAB", Tries: 1, LookDeg: 90}
	p.Reach, p.Lead = 3, 2
	w.fight(engine(t, p), 12*time.Second)
	handed := time.Duration(-1)
	for _, tk := range w.log {
		held := func(k string) bool { return slices.Contains(tk.out.Hold, k) }
		if handed < 0 && held("F10") && tk.dist > p.Reach+p.Lead+1.5 {
			handed = tk.at
		}
		if handed >= 0 && tk.out.Trace.Phase == PhaseApproach {
			if held("W") {
				t.Fatalf("W held at %v after the game took the walk over", tk.at)
			}
			for _, tap := range tk.out.Taps {
				if tap.Key == "SPACE" {
					t.Fatalf("jumped at %v after the game took the walk over", tk.at)
				}
			}
		}
	}
	if handed < 0 || handed > 5*time.Second {
		t.Fatalf("the game's walk took over at %v, want within a few seconds of the block", handed)
	}
}
