// Package turn turns a game camera smoothly by relative mouse moves, sent
// often and small: the rate asked for is a share of the remaining error,
// it grows with bounded acceleration and drops at once, so the view neither
// steps nor overshoots, and the fractions of a pixel not sent yet carry
// over to the next move. Following a route (pkg/follow) and facing a fight's
// target (pkg/combat) both turn this way.
package turn

import "math"

// Params shape the turn: Response is the rate asked for per degree of
// error, per second; MaxRateDeg and MaxAccelDeg bound the rate and how fast
// it grows; an error within DeadbandDeg is left alone (a fix's noise).
type Params struct {
	Response, MaxRateDeg, MaxAccelDeg, DeadbandDeg float64
}

// Defaults suit a third-person camera: a quarter-second time constant.
var Defaults = Params{Response: 4, MaxRateDeg: 240, MaxAccelDeg: 720, DeadbandDeg: 0.75}

// Rate is the next turn rate, in degrees a second, of an axis turning at w
// with e degrees left, over a tick of dt seconds: never more than closes the
// error within the tick.
func Rate(w, e, dt float64, p Params) float64 {
	want := Clamp(Deadband(e, p.DeadbandDeg)*p.Response, p.MaxRateDeg)
	if dt > 0 {
		want = Clamp(want, math.Abs(e)/dt)
	}
	if want*w <= 0 || math.Abs(want) <= math.Abs(w) {
		// slowing down or reversing: at once (a reverse starts from rest)
		if want*w <= 0 {
			w = 0
		} else {
			return want
		}
	}
	return w + Clamp(want-w, p.MaxAccelDeg*dt)
}

// Pixels converts degrees to whole mouse pixels, carrying the fraction.
type Pixels struct{ carry float64 }

// Of is the pixels for deg at pxPerDeg.
func (c *Pixels) Of(deg, pxPerDeg float64) int {
	f := deg*pxPerDeg + c.carry
	n := int(math.Round(f))
	c.carry = f - float64(n)
	return n
}

// Reset drops the carried fraction.
func (c *Pixels) Reset() { c.carry = 0 }

// Clamp bounds v to [-m, m].
func Clamp(v, m float64) float64 { return math.Max(-m, math.Min(m, v)) }

// Deadband shrinks an error toward zero by db.
func Deadband(e, db float64) float64 {
	if math.Abs(e) <= db {
		return 0
	}
	return e - math.Copysign(db, e)
}
