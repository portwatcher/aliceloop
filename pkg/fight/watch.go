package fight

import (
	"math"
	"time"
)

// watch keeps a following camera on the target while the game walks or
// turns the character. On the screen, the camera aims at its mark. Off
// it a while, beside or behind (live, 2026-11-20: Tab selected an enemy
// behind, the game walked the character there and the camera stayed,
// looking at nothing; the owner: "the camera does not lock on"), it
// looks toward the side the target was last seen on, as a player turns
// to find what they selected: a whole turn at most for one target, so
// one whose mark never shows is not looked for in circles. The look's
// speed carries into the aim, with no stop between them.
func (e *Engine) watch(now time.Time, dt time.Duration, f Facts, out *Output) {
	yaw, seen := e.aimOnLook(now, dt, f, out)
	switch {
	case seen:
		e.bearingSeen, e.swept = e.t, 0
		if math.Abs(yaw) > 1 {
			e.side = math.Copysign(1, yaw)
		}
	case e.t-e.bearingSeen > ms(e.p.Timing.LostMS) && e.swept < 360:
		e.swept += e.sweep(dt, 360-e.swept, out)
	}
}

// aimOnLook is aim, the speed of a look that just found the target carried
// into it: the camera goes on turning, with no stop between the two.
func (e *Engine) aimOnLook(now time.Time, dt time.Duration, f Facts, out *Output) (float64, bool) {
	if yaw, _, at, ok := f.Bearing(); ok && now.Sub(at) <= ms(e.p.Timing.FreshMS) &&
		e.sweepAt != never && e.t-e.sweepAt <= 3*maxTick/2 {
		// no faster than the aim itself would turn there: a look at 240
		// degrees a second that found the target 8 degrees off went on at
		// its rate for a tick and dropped to 60, a jolt (live, 2026-11-20)
		tyaw, _ := e.turnedSince(at)
		left := yaw - tyaw
		e.wYaw = math.Copysign(math.Min(e.sweepV, math.Abs(left)*e.p.Camera.Turn.Response), left)
		e.sweepAt = never
	}
	return e.aim(now, dt, f, out)
}
