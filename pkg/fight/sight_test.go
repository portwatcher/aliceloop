package fight

import (
	"math"
	"testing"
	"time"
)

// tabbing is a profile that selects with Tab and lets the game walk and
// turn the character, as Aion 2's does; the world's Tab takes the enemy
// nearest the screen's centre, in view only.
func tabbing(w *world) Profile {
	w.autoLock, w.autoApproach, w.arc = false, true, 360
	w.tabInView, w.tabAhead = true, true
	p := gameDriven(true)
	p.Acquire = Acquire{Kind: AcquireKey, Key: "TAB", Tries: 2, LookDeg: 90}
	p.Camera.FaceDeg, p.Camera.LookDegPerS = 5, 120
	return p
}

// Two enemies in view: a far one dead ahead and a near one off to the
// side. Tab alone takes the one ahead and the character walks past the
// near one to it (live, 2026-11-17: a fight began on a stone 22 m off).
// Seeing them, the camera turns at the near one first and Tab takes it.
func TestLooksAtTheNearEnemyBeforeSelecting(t *testing.T) {
	fight := func(sight bool) (*world, *mob, *mob, Result) {
		far, near := polar(14, 0), polar(6, 28)
		w := newWorld(far, near)
		w.sight = sight
		p := tabbing(w)
		e := engine(t, p)
		var first *mob
		for w.since() < 30*time.Second {
			var f Facts = w
			if sight {
				f = seeing{w}
			}
			out := e.Tick(w.now, f)
			w.apply(out)
			w.log = append(w.log, tick{at: w.since(), out: out})
			if first == nil && w.target != nil {
				first = w.target
			}
			if out.Done {
				return w, first, near, out.Result
			}
			w.step(10 * time.Millisecond)
		}
		return w, first, near, Result{Outcome: "running"}
	}
	_, first, near, _ := fight(false)
	if first == near {
		t.Fatal("without sight Tab took the near enemy; the test's far one is not the one ahead")
	}
	w, first, near, r := fight(true)
	if first != near {
		t.Fatalf("with sight the first target was not the near enemy (%+v)", r)
	}
	tabs := w.tapped("TAB")
	if len(tabs) == 0 || tabs[0] < 200*time.Millisecond {
		t.Fatalf("Tab at %v: the camera did not turn at the enemy first", tabs)
	}
	// the turn is a smooth one: no tick moves the mouse by more than a player's flick
	for _, tk := range w.log {
		if tk.at < tabs[0] && math.Abs(float64(tk.out.DX)) > 0.05*240*7.2+1 {
			t.Fatalf("a jump of %d pixels at %v", tk.out.DX, tk.at)
		}
	}
}

// An enemy off the screen to one side: the fight looks round. Blind, it
// turns its whole step and the enemy ends up on the other side of the
// centre, to be turned back at once selected (the owner's "it looks like
// a robot", 2026-11-18). Seeing, the look ends as soon as the enemy shows
// and the camera settles on it, never swinging past.
func TestALookRoundEndsWhenAnEnemyShows(t *testing.T) {
	fight := func(sight bool) (past float64, took time.Duration) {
		w := newWorld(polar(8, 60))
		w.sight = sight
		e := engine(t, tabbing(w))
		for w.since() < 30*time.Second {
			var f Facts = w
			if sight {
				f = seeing{w}
			}
			w.apply(e.Tick(w.now, f))
			if w.target != nil {
				return past, w.since()
			}
			past = math.Min(past, w.bearing(w.mobs[0])) // negative: the camera turned past it
			w.step(10 * time.Millisecond)
		}
		return past, w.since()
	}
	blindPast, blind := fight(false)
	if blindPast > -20 {
		t.Fatalf("blind, the camera swung only %.0f degrees past the enemy; the test's look does not overshoot", -blindPast)
	}
	past, seen := fight(true)
	if past < -6 {
		t.Fatalf("seeing, the camera swung %.0f degrees past the enemy", -past)
	}
	if seen > blind+300*time.Millisecond {
		t.Fatalf("selected after %v seeing, %v blind", seen, blind)
	}
}

// Facts that see no enemy at all change nothing: the key is tried as
// before and the fight gives up after its looks.
func TestSightWithNothingInViewSelectsAsBefore(t *testing.T) {
	run := func(sight bool) Result {
		w := newWorld()
		w.sight = sight
		return w.fight(engine(t, tabbing(w)), time.Minute)
	}
	a, b := run(false), run(true)
	if a.Outcome != b.Outcome || a.Code != b.Code || math.Abs(a.Seconds-b.Seconds) > 0.05 {
		t.Fatalf("blind %+v, seeing %+v", a, b)
	}
}

// An enemy that keeps ahead of the turn is selected where it is after a
// while: facing has a limit.
func TestFacingGivesWayToTheKey(t *testing.T) {
	w := newWorld()
	e := engine(t, tabbing(w))
	now := epoch
	f := &fixed{world: w, foes: []Foe{{Yaw: 30, Size: 0.02}}}
	var tabAt time.Duration = -1
	for i := 0; i < 400 && tabAt < 0; i++ {
		f.at = now
		out := e.Tick(now, f)
		for _, tap := range out.Taps {
			if tap.Key == "TAB" {
				tabAt = now.Sub(epoch)
			}
		}
		now = now.Add(10 * time.Millisecond)
	}
	if tabAt < faceLimit || tabAt > faceLimit+200*time.Millisecond {
		t.Fatalf("Tab at %v, want just after %v", tabAt, faceLimit)
	}
}

// fixed are facts of an empty screen with enemies that stay where they
// are on it however the camera turns.
type fixed struct {
	*world
	foes []Foe
	at   time.Time
}

func (f *fixed) Foes() ([]Foe, time.Time, bool) { return f.foes, f.at, true }

// pitching is a fight the game drives with the camera following in yaw and
// pitch; the target's mark shows low degrees below the line the pitch
// holds it at.
func pitching(t *testing.T, low, band, limit float64) *world {
	t.Helper()
	w := newWorld(polar(10, 10))
	w.autoApproach, w.arc = true, 360
	w.markLow, w.pitchPx = low, 13.6
	p := gameDriven(true)
	p.Camera.PitchPxPerDeg, p.Camera.PitchBandDeg, p.Camera.PitchLimitDeg = 13.6, band, limit
	want(t, w.fight(engine(t, p), time.Minute), OutcomeKilled, "")
	return w
}

// slack is how near its aim a turn stops: the turn's own deadband.
const slack = 2.0

// A mark a little off its line is left where it is; one farther off is
// brought to the band's edge, not to the line.
func TestThePitchLeavesAMarkInsideItsBand(t *testing.T) {
	if w := pitching(t, 4, 0, 0); w.pitched > 4 || w.pitched < 4-slack {
		t.Fatalf("without a band the pitch turned %.1f degrees, want 4", w.pitched)
	}
	if w := pitching(t, 4, 6, 0); w.pitched != 0 {
		t.Fatalf("a mark 4 degrees low in a band of 6 turned the pitch %.1f degrees", w.pitched)
	}
	if w := pitching(t, -11, 6, 0); w.pitched < -5 || w.pitched > -5+slack {
		t.Fatalf("a mark 11 degrees high in a band of 6 turned the pitch %.1f degrees, want -5", w.pitched)
	}
}

// A mark read far below its line (live, 2026-11-17: red text at the
// bottom of the screen taken for the target's plate) turns the pitch as
// far as the fight's limit and no farther: the view is never one from
// above.
func TestThePitchStopsAtTheFightsLimit(t *testing.T) {
	if w := pitching(t, 40, 6, 0); w.pitched < 30 {
		t.Fatalf("without a limit the pitch turned %.1f degrees; the test's mark does not press the view down", w.pitched)
	}
	w := pitching(t, 40, 6, 12)
	if w.pitched > 12 || w.pitched < 12-slack {
		t.Fatalf("the pitch turned %.1f degrees, want the limit's 12", w.pitched)
	}
	if w := pitching(t, -40, 6, 12); w.pitched < -12 || w.pitched > -12+slack {
		t.Fatalf("the pitch turned %.1f degrees up, want the limit's -12", w.pitched)
	}
}

func TestThePitchsBandAndLimitAreChecked(t *testing.T) {
	for _, c := range []Camera{{PitchBandDeg: -1}, {PitchBandDeg: 50}, {PitchLimitDeg: -1}, {PitchLimitDeg: 90}} {
		p := gameDriven(true)
		p.Camera.PitchBandDeg, p.Camera.PitchLimitDeg = c.PitchBandDeg, c.PitchLimitDeg
		if _, err := New(p); err == nil {
			t.Fatalf("band %v limit %v was taken", c.PitchBandDeg, c.PitchLimitDeg)
		}
	}
}
