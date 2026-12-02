package combat

import (
	"math"
	"time"
)

// levelPushDeg is how far the camera is pushed down before it is raised to
// LevelDeg: past the pitch's lower limit from any view (the limit was
// about 35 degrees below Aion 2's view ahead, live 2026-11-14), so the
// raise starts from a known pitch whatever the camera looked at.
const levelPushDeg = 95

// camera runs the camera's own script, ahead of the fight: the level at
// the start, then a turn to look elsewhere after a Select found nothing.
// Each moves at CamDegPerS, a continuous turn as a player drags the
// camera, not a jump. It says whether it moved the camera this tick; the
// fighter then presses nothing.
func (f *Fighter) camera(now time.Time, dt float64, d *Decision) bool {
	p := f.p
	// a tick late (the first, or after a stall) turns no further than one
	// on time: the camera never jumps
	step := p.CamDegPerS * math.Min(dt, 0.05)
	switch {
	case f.levelPush > 0:
		s := math.Min(step, f.levelPush)
		f.levelPush -= s
		d.DY = f.pitch.Of(s, p.PitchPxPerDeg)
		return true
	case f.levelRise > 0:
		s := math.Min(step, f.levelRise)
		f.levelRise -= s
		d.DY = f.pitch.Of(-s, p.PitchPxPerDeg)
		return true
	case f.lookLeft > 0:
		s := math.Min(step, f.lookLeft)
		f.lookLeft -= s
		if f.lookLeft <= 0 {
			f.lookEnd = now
		}
		if d.DX = f.px.Of(s, p.YawPxPerDeg); d.DX != 0 {
			f.cmds = append(f.cmds, command{at: now, yaw: float64(d.DX) / p.YawPxPerDeg})
		}
		return true
	}
	return false
}

// startLevel levels the camera once, at the fight's first tick, when the
// fighter knows the pitch's gain.
func (f *Fighter) startLevel() {
	if f.leveled {
		return
	}
	f.leveled = true
	if f.p.LevelDeg > 0 && f.p.PitchPxPerDeg != 0 {
		f.levelPush, f.levelRise = levelPushDeg, f.p.LevelDeg
	}
}

// search is the fight with no target: Select, and when it found nothing
// within SelectEveryMS, turn LookDeg and Select again, up to a whole turn
// (LookDeg 0: Select once). It says whether the search still goes on, so
// an idle fight does not end before it looked all round.
func (f *Fighter) search(now time.Time, st Status, idle bool, d *Decision) bool {
	p := f.p
	looking := p.LookDeg > 0 && f.looked < 360
	switch {
	case f.afterLook:
		f.selectIfDue(now, d)
		if d.Press != "" {
			f.afterLook = false
		}
	case st.UnderAttack || !idle && f.selects == 0:
		f.selectIfDue(now, d)
	case looking && f.selects > 0 && now.Sub(f.lastSelect) >= ms(p.SelectEveryMS):
		f.lookLeft, f.afterLook = p.LookDeg, true
		f.looked += p.LookDeg
	}
	return looking || f.afterLook
}

// seekMarkAfter is how long a selected target may stay off the screen
// before the camera turns to look for it.
const seekMarkAfter = time.Second

// seekMark turns the camera LookDeg at a time, up to a whole turn, while a
// target is selected but its marker is not on the screen (behind the
// character, or the camera facing elsewhere): a player turns to find what
// they selected. A marker seen ends the search (OnFrame).
func (f *Fighter) seekMark(now time.Time, target bool) {
	p := f.p
	if !target || f.f.Marker || p.LookDeg <= 0 || f.lookLeft > 0 || f.sought >= 360 {
		return
	}
	since := f.start
	for _, t := range []time.Time{f.markSeen, f.lookEnd} {
		if t.After(since) {
			since = t
		}
	}
	if now.Sub(since) < seekMarkAfter {
		return
	}
	f.lookLeft = p.LookDeg
	f.sought += p.LookDeg
}
