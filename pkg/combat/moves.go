package combat

import (
	"math"
	"time"

	"github.com/portwatcher/aliceloop/pkg/turn"
)

// face turns the camera toward the target's overhead bar: its bearing at
// the frame, less what the mouse turned since. It says whether the target
// is ahead enough to walk at.
func (f *Fighter) face(now time.Time, dt float64, target bool, age time.Duration, d *Decision, st *Status) bool {
	p := f.p
	if !target || !f.f.Marker || age >= time.Second {
		f.w, f.wy = 0, 0
		return target && !f.f.Marker && p.WalkBlind
	}
	f.pitchAim(now, dt, d)
	err := f.aim
	for _, c := range f.cmds {
		err -= c.yaw
	}
	st.AimDeg = err
	var deg float64
	f.w, deg = turn.Step(f.w, err, dt, p.Turn)
	if dx := f.px.Of(deg, p.YawPxPerDeg); dx != 0 {
		d.DX = dx
		f.cmds = append(f.cmds, command{at: now, yaw: float64(dx) / p.YawPxPerDeg})
	}
	return math.Abs(err) <= p.FaceDeg
}

// move holds the movement keys: walk in on a far target ahead, step back
// from one too close, circle one in reach; target is a target to fight
// (an unwanted one is not walked at).
func (f *Fighter) move(now time.Time, target, facing bool, d *Decision, st *Status) {
	p := f.p
	if target && st.Far {
		if f.farFrom.IsZero() {
			f.farFrom = now
		}
	} else {
		f.farFrom = time.Time{}
	}
	d.Forward = target && st.Far && facing
	if d.Forward {
		if f.closingFrom.IsZero() {
			f.closingFrom = now
		}
		st.Stuck = now.Sub(f.closingFrom) > ms(p.ApproachMS)
	} else {
		f.closingFrom = time.Time{}
	}
	st.Closing = d.Forward
	d.Back = target && f.c.Close && !st.Far
	st.Backing = d.Back
	if p.StrafeMS > 0 && target && !st.Far && facing {
		hitSince := !f.lastHurt.IsZero() && f.lastHurt.After(f.sideAt.Add(300*time.Millisecond))
		if f.sideAt.IsZero() || now.Sub(f.sideAt) >= ms(p.StrafeMS) || hitSince {
			if !f.sideAt.IsZero() {
				f.side = 1 - f.side
			}
			f.sideAt = now
		}
		d.Strafe = f.sideKey()
	} else {
		f.sideAt = time.Time{}
	}
	st.Strafe = d.Strafe
}

func (f *Fighter) sideKey() string {
	return []string{f.p.StrafeLeft, f.p.StrafeRight}[f.side]
}

// dodge rolls aside when danger shows or right after a heavy hit: the
// evade key tapped with a side key held, the other side from the last
// roll. It says whether this tick is the roll.
func (f *Fighter) dodge(now time.Time, d *Decision, st *Status) bool {
	p := f.p
	if p.Evade == "" || !f.fresh || !f.evade.IsZero() && now.Sub(f.evade) < ms(p.EvadeEveryMS) {
		return false
	}
	why := ""
	switch {
	case f.c.Danger:
		why = "danger"
	case f.f.Danger:
		why = "zone"
	case !f.heavy.IsZero() && now.Sub(f.heavy) < 500*time.Millisecond:
		why = "heavy hit"
	}
	if why == "" {
		return false
	}
	f.side = 1 - f.side
	f.sideAt, f.evade, f.lastPress = now, now, now
	if k := f.sideKey(); k != "" {
		d.Strafe = k
	}
	d.Forward, d.Back = false, false
	d.Press, d.HoldMS = p.Evade, 80
	st.Evading, st.Strafe, st.Pressed = why, d.Strafe, d.Press
	return true
}

// unstick jumps when a walk in has not reached the target, and selects
// another enemy when even that did not help (none for a boss walked at
// blind: there is no other).
func (f *Fighter) unstick(now time.Time, d *Decision) {
	p := f.p
	if now.Sub(f.closingFrom) > 2*ms(p.ApproachMS) && !p.WalkBlind {
		f.selectIfDue(now, d)
		return
	}
	if f.fresh && now.Sub(f.jumpAt) >= 2*time.Second && now.Sub(f.lastPress) >= ms(p.GapMS) {
		f.jumpAt, f.lastPress = now, now
		d.Press, d.HoldMS = p.Jump, 80
	}
}

// pitchAim turns the camera's pitch to hold the target's marker at AimY of
// the screen's height: a positive dy looks down, so a marker low on the
// screen is followed down. It turns as the yaw does (pkg/turn), less what
// it turned since the frame it measured on.
func (f *Fighter) pitchAim(now time.Time, dt float64, d *Decision) {
	p := f.p
	if p.AimY <= 0 || p.PitchPxPerDeg == 0 {
		return
	}
	err := f.aimY
	for _, c := range f.pcmds {
		err -= c.yaw
	}
	var deg float64
	f.wy, deg = turn.Step(f.wy, err, dt, p.Turn)
	if dy := f.pitch.Of(deg, p.PitchPxPerDeg); dy != 0 {
		d.DY = dy
		f.pcmds = append(f.pcmds, command{at: now, yaw: float64(dy) / p.PitchPxPerDeg})
	}
}
