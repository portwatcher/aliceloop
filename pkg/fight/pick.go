package fight

import (
	"math"
	"time"

	"github.com/portwatcher/aliceloop/pkg/turn"
)

// A player sees an enemy, puts the crosshair on it and selects it. The
// fight did the first half in yaw alone and pressed the select key, and
// the game took whichever enemy its key prefers: to the owner it looked
// random (2026-11-20, "a person moves the view's crosshair onto the
// monster, then locks it and fights"). With the enemies' plates seen, the
// camera now turns in yaw and in pitch until the crosshair is on the
// nearest enemy, presses the key, and checks that the target taken is
// that one: its mark shows under the crosshair. Another one taken, the key
// goes again, as a player tabs on to the one they meant.

const (
	// maxRepicks bounds how often the key goes again for the one meant.
	maxRepicks = 2
	// pickSettle is how long a selection takes to show its mark.
	pickSettle = 200 * time.Millisecond
)

// pitchOff says the crosshair is still above or below the enemy faced, as
// far as the pitch's limit lets it get there.
func (e *Engine) pitchOff() bool {
	return e.faceLow && e.p.Camera.PitchPxPerDeg != 0 && math.Abs(e.pitchLeft(e.facePitch)) > e.faceDeg()
}

// pitchLeft is the pitch still to turn by pitch, within the fight's limit.
func (e *Engine) pitchLeft(pitch float64) float64 {
	if l := e.p.Camera.PitchLimitDeg; l > 0 {
		return turn.Clamp(e.pitched+pitch, l) - e.pitched
	}
	return pitch
}

// steerPitch turns the camera's pitch at the enemy faced, so the crosshair
// lands on it rather than above or below it.
func (e *Engine) steerPitch(dt time.Duration, out *Output) {
	c := e.p.Camera
	if !e.faceLow || c.PitchPxPerDeg == 0 {
		return
	}
	var d float64
	e.wPitch, d = turn.Step(e.wPitch, e.pitchLeft(e.facePitch), dt.Seconds(), c.Turn)
	e.turned(e.last, 0, e.pxPitch.Of(d, c.PitchPxPerDeg), out)
}

// walkDeg is how near the centre the target is for the approach to walk
// at it: face_deg, or 12 degrees when that is tighter. The crosshair goes
// onto an enemy within face_deg before it is selected; a walk that waited
// for as much went and stopped as the target swayed (2026-11-20: face_deg
// 4).
func (e *Engine) walkDeg() float64 {
	return math.Max(e.p.Camera.FaceDeg, 12)
}

// pickDeg is how far from the crosshair the mark of the target taken may
// show and still be the enemy the crosshair was on.
func (e *Engine) pickDeg() float64 {
	return math.Max(2*e.faceDeg(), 6)
}

// checkPick judges the target the key took with the crosshair on an
// enemy: wait reports that the fight holds on it, why says what for.
func (e *Engine) checkPick(f Facts) (string, bool) {
	yaw, _, at, ok := f.Bearing()
	fresh := ok && e.last.Sub(at) <= ms(e.p.Timing.FreshMS) && at.After(e.last.Add(-(e.t - e.checkFrom)))
	if fresh {
		tyaw, _ := e.turnedSince(at)
		yaw -= tyaw
	}
	since := e.t - e.checkFrom
	switch {
	case fresh && math.Abs(yaw) <= e.pickDeg():
		e.checking = false
		return "", false
	case since < pickSettle || !fresh && since < ms(e.p.Timing.SelectEveryMS):
		return "whether the key took the enemy under the crosshair is not seen yet", true
	case e.repicks < maxRepicks && e.foeUnderCrosshair(f):
		e.repicks++
		e.checkFrom, e.retab = e.t, true
		return "the key took another enemy than the one under the crosshair: again", true
	}
	e.checking = false
	return "", false
}

// foeUnderCrosshair says an enemy's plate is still where the crosshair is.
func (e *Engine) foeUnderCrosshair(f Facts) bool {
	s, ok := f.(Sighted)
	if !ok {
		return false
	}
	foes, at, ok := s.Foes()
	if !ok {
		return false
	}
	dyaw, _ := e.turnedSince(at)
	for _, foe := range foes {
		if math.Abs(foe.Yaw-dyaw) <= 1.5*e.faceDeg() {
			return true
		}
	}
	return false
}

// verify presses the select key again when checkPick asked for it.
func (e *Engine) verify(out *Output) {
	if e.retab && e.p.Acquire.Kind == AcquireKey {
		out.Taps = append(out.Taps, Tap{Key: e.p.Acquire.Key, HoldMS: tapMS})
	}
	e.retab = false
}
