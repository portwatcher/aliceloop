package combat

import (
	"testing"
	"time"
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
