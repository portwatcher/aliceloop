package fight

import (
	"testing"
	"time"
)

// Two enemies in view, and a game whose Tab takes the first one in view
// it lists, not the one the crosshair is on (the owner, 2026-11-20: it
// selects at random, a person puts the crosshair on the monster and locks
// it). The camera turns at the near one, Tab takes the far one, whose mark
// shows away from the crosshair: Tab goes again and takes the near one,
// which is the first fought.
func TestTabsAgainForTheEnemyUnderTheCrosshair(t *testing.T) {
	far, near := polar(14, -8), polar(6, 20)
	w := newWorld(far, near)
	w.sight = true
	p := tabbing(w)
	w.tabAhead = false // the first in view it lists: the far one
	r := w.fight(engine(t, p), 30*time.Second)
	want(t, r, OutcomeKilled, "")
	tabs := w.tapped("TAB")
	if len(tabs) < 2 {
		t.Fatalf("Tab at %v: the far one taken was kept", tabs)
	}
	for _, tk := range w.log {
		if tk.out.Trace.Phase == PhaseEngage && tk.dist > 10 {
			t.Fatalf("engaged a target %.0f m off at %v: the far one, not the one under the crosshair", tk.dist, tk.at)
		}
	}
	if near.hp > 0 {
		t.Fatalf("the near enemy, the one under the crosshair, was not killed (hp %.2f)", near.hp)
	}
}

// An enemy ahead whose bar shows 8 degrees below the crosshair's line:
// the camera pitches down until the crosshair is on it before Tab goes,
// within the fight's pitch limit.
func TestPutsTheCrosshairOnTheEnemyBeforeSelecting(t *testing.T) {
	aim := func(limit float64) (pitched float64, tabAt time.Duration) {
		w := newWorld()
		p := tabbing(w)
		p.Camera.PitchPxPerDeg, p.Camera.PitchLimitDeg = 13.6, limit
		e := engine(t, p)
		f := &fixed{world: w, foes: []Foe{{Yaw: 2, Size: 0.02, Pitch: 8, HasPitch: true}}, at: epoch}
		now := epoch
		tabAt = -1
		dy := 0
		for i := 0; i < 300 && tabAt < 0; i++ {
			out := e.Tick(now, f)
			dy += out.DY
			for _, tap := range out.Taps {
				if tap.Key == "TAB" {
					tabAt = now.Sub(epoch)
				}
			}
			now = now.Add(10 * time.Millisecond)
		}
		return float64(dy) / 13.6, tabAt
	}
	pitched, tabAt := aim(0)
	if tabAt < 0 || tabAt >= faceLimit {
		t.Fatalf("Tab at %v, want once the crosshair is on the enemy, before the facing's limit", tabAt)
	}
	if pitched < 8-5 || pitched > 8+1 {
		t.Fatalf("pitched %.1f degrees down before Tab, want the crosshair within 5 of the enemy 8 below", pitched)
	}
	pitched, tabAt = aim(4)
	if pitched > 4.2 || tabAt < 0 || tabAt >= faceLimit {
		t.Fatalf("with a limit of 4 pitched %.1f and Tab at %v: want at most the limit, and Tab without waiting", pitched, tabAt)
	}
}

// A tick that comes late in a look round (a key's press held the helper's
// pipe, live 2026-11-20: one tick of 176 px) turns no more than a tick
// may; the rest of the look goes on after it.
func TestALateTickDoesNotJumpALook(t *testing.T) {
	w := newWorld()
	p := tabbing(w)
	p.Camera.LookDegPerS = 240
	e := engine(t, p)
	now := epoch
	worst, looked := 0, false
	for i := 0; i < 400; i++ {
		step := 10 * time.Millisecond
		if i%25 == 24 {
			step = 300 * time.Millisecond
		}
		now = now.Add(step)
		out := e.Tick(now, w)
		if out.Trace.Phase == PhaseAcquire && out.DX != 0 {
			looked = true
		}
		if out.DX > worst || -out.DX > worst {
			worst = max(out.DX, -out.DX)
		}
	}
	if !looked {
		t.Fatal("no look round happened")
	}
	if lim := 86 + 2; worst > lim { // 240 degrees a second for 50 ms, 7.2 px a degree
		t.Fatalf("a tick turned %d px, want at most %d", worst, lim)
	}
}
