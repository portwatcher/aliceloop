package combat

import (
	"math"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/turn"
)

// tickFor feeds a frame with nothing selected every 100 ms and ticks every
// 10 ms for d, returning the decisions.
func tickFor(f *Fighter, start time.Time, d time.Duration) []Decision {
	var out []Decision
	for t := time.Duration(0); t <= d; t += 10 * time.Millisecond {
		now := start.Add(t)
		if t%(100*time.Millisecond) == 0 {
			f.OnFrame(Features{}, Checks{}, now)
		}
		dec := f.Tick(now)
		out = append(out, dec)
		if dec.Done {
			break
		}
	}
	return out
}

// The camera is pushed down past the limit, then raised LevelDeg, in a
// continuous turn, before the fight presses anything.
func TestTheFightLevelsTheCameraFirst(t *testing.T) {
	f, err := New(testSpec(), Params{YawPxPerDeg: 5, PitchPxPerDeg: 10, LevelDeg: 55, CamDegPerS: 100, EndAfterMS: 5000})
	if err != nil {
		t.Fatal(err)
	}
	var down, up, biggest int
	raised := false
	for _, d := range tickFor(f, time.Unix(100, 0), 3*time.Second) {
		switch {
		case d.DY > 0:
			if raised {
				t.Fatal("pushed down again after the raise began")
			}
			down += d.DY
		case d.DY < 0:
			raised = true
			up -= d.DY
		}
		biggest = max(biggest, d.DY, -d.DY)
		if (d.DY != 0) && d.Press != "" {
			t.Fatalf("pressed %s while turning the camera", d.Press)
		}
	}
	if down != levelPushDeg*10 || up != 550 {
		t.Fatalf("down %d up %d, want %d and 550", down, up, levelPushDeg*10)
	}
	if biggest > 60 { // 6 degrees: one late tick at most
		t.Fatalf("a step of %d px: a jump, not a turn", biggest)
	}
}

// With nothing to select, the fight looks all round, LookDeg at a time,
// selecting after each turn, and only then ends.
func TestTheFightLooksAroundForATarget(t *testing.T) {
	f, err := New(testSpec(), Params{YawPxPerDeg: 5, LookDeg: 90, CamDegPerS: 180, SelectEveryMS: 500, EndAfterMS: 1000})
	if err != nil {
		t.Fatal(err)
	}
	selects, yaw := 0, 0
	var last Decision
	for _, d := range tickFor(f, time.Unix(100, 0), 20*time.Second) {
		if d.Press == "TAB" {
			selects++
		}
		yaw += d.DX
		last = d
	}
	if selects != 5 || yaw != 360*5 {
		t.Fatalf("%d selects, %d px turned; want 5 and %d", selects, yaw, 360*5)
	}
	if !last.Done {
		t.Fatal("the search did not end")
	}
}

// A target selected but not on the screen (behind the character) is
// looked for, LookDeg at a time up to a whole turn, and not struck at; the
// marker in sight ends the search.
func TestTheFightTurnsToFindTheSelectedTarget(t *testing.T) {
	f, err := New(testSpec(), Params{YawPxPerDeg: 5, LookDeg: 90, CamDegPerS: 180, EndAfterMS: 60000})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Unix(100, 0)
	selected := Checks{TargetRead: true, Target: true}
	yaw := 0
	for ms := 0; ms <= 15000; ms += 10 {
		now := start.Add(time.Duration(ms) * time.Millisecond)
		if ms%100 == 0 {
			f.OnFrame(Features{}, selected, now)
		}
		d := f.Tick(now)
		yaw += d.DX
		if d.Press != "" {
			t.Fatalf("pressed %s at a target not on the screen", d.Press)
		}
	}
	if yaw != 360*5 {
		t.Fatalf("turned %d px looking, want a whole turn (%d)", yaw, 360*5)
	}
	// in sight: the search is over, and no new one starts
	f2, _ := New(testSpec(), Params{YawPxPerDeg: 5, LookDeg: 90, CamDegPerS: 180, EndAfterMS: 60000})
	for ms := 0; ms <= 5000; ms += 10 {
		now := start.Add(time.Duration(ms) * time.Millisecond)
		if ms%100 == 0 {
			f2.OnFrame(Features{Marker: ms >= 1500}, selected, now)
		}
		f2.seekMark(now, true)
		f2.camera(now, 0.01, &Decision{})
	}
	if f2.sought != 0 || f2.lookLeft != 0 {
		t.Fatalf("still looking with the target in sight: sought %v, left %v", f2.sought, f2.lookLeft)
	}
}

// The pitch holds the target's marker at AimY of the screen: a marker low
// on the screen (a target walked up to) is followed down until it sits
// there, in a turn, not a jump.
func TestThePitchHoldsTheTargetOnTheScreen(t *testing.T) {
	const w, h, hfov, gain = 1280, 720, 75.0, 10.0
	f, err := New(testSpec(), Params{YawPxPerDeg: 5, PitchPxPerDeg: gain, HFOVDeg: hfov, AimY: 0.4, EndAfterMS: 60000})
	if err != nil {
		t.Fatal(err)
	}
	focal := float64(w) / 2 / math.Tan(hfov*math.Pi/360)
	below := 20.0 // the marker's angle below the screen's centre
	y := func() float64 { return float64(h)/2 + focal*math.Tan(below*math.Pi/180) }
	start := time.Unix(100, 0)
	selected := Checks{TargetRead: true, Target: true}
	biggest := 0
	for ms := 0; ms <= 4000; ms += 10 {
		now := start.Add(time.Duration(ms) * time.Millisecond)
		if ms%100 == 0 {
			f.OnFrame(Features{Width: w, Height: h, Marker: true, MarkerX: w / 2, MarkerY: y()}, selected, now)
		}
		d := f.Tick(now)
		below -= float64(d.DY) / gain // looking down raises the marker
		biggest = max(biggest, d.DY, -d.DY)
	}
	// within the turn's dead band (3 degrees) of AimY: the camera stops
	// there rather than hunt
	if got, want := y(), 0.4*h; math.Abs(got-want) > focal*math.Tan(3.5*math.Pi/180) {
		t.Fatalf("the marker sits at y %.0f, want about %.0f", got, want)
	}
	if biggest > 60 {
		t.Fatalf("a pitch step of %d px: a jump", biggest)
	}
}

// A camera that shows a turn 150 ms after it is sent (the game's
// smoothing, the capture): the fight counts the turns sent within the lag
// as still owed and centres the target, without hunting about it.
func TestTheAimAllowsForTheCamerasLag(t *testing.T) {
	const w, h, hfov, gain, lag = 1280, 720, 75.0, 8.0, 150 * time.Millisecond
	focal := float64(w) / 2 / math.Tan(hfov*math.Pi/360)
	type sent struct {
		at  time.Time
		deg float64
	}
	run := func(lagMS int) (final float64, crossings int) {
		f, err := New(testSpec(), Params{YawPxPerDeg: gain, HFOVDeg: hfov, CameraLagMS: lagMS, EndAfterMS: 60000,
			Turn: turn.Params{Response: 8, MaxRateDeg: 240, MaxAccelDeg: 720, DeadbandDeg: 1.5}})
		if err != nil {
			t.Fatal(err)
		}
		var moves []sent
		shown := func(at time.Time) float64 {
			yaw := 0.0
			for _, m := range moves {
				if !m.at.After(at.Add(-lag)) {
					yaw += m.deg
				}
			}
			return yaw
		}
		start := time.Unix(100, 0)
		selected := Checks{TargetRead: true, Target: true}
		prev := 0.0
		for ms := 0; ms <= 4000; ms += 10 {
			now := start.Add(time.Duration(ms) * time.Millisecond)
			right := 20 - shown(now) // the target's bearing on the screen
			if ms%300 == 0 {
				x := float64(w)/2 + focal*math.Tan(right*math.Pi/180)
				f.OnFrame(Features{Width: w, Height: h, Marker: true, MarkerX: x, MarkerY: 0.4 * h}, selected, now)
			}
			if d := f.Tick(now); d.DX != 0 {
				moves = append(moves, sent{now, float64(d.DX) / gain})
			}
			if ms > 500 && right*prev < 0 {
				crossings++
			}
			prev = right
		}
		return 20 - shown(start.Add(4*time.Second)), crossings
	}
	final, crossings := run(150)
	if math.Abs(final) > 2 || crossings > 1 {
		t.Fatalf("with the lag allowed for: %.1f degrees off, crossed the target %d times", final, crossings)
	}
}
