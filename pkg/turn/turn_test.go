package turn

import (
	"math"
	"testing"
)

var p = Params{Response: 3, MaxRateDeg: 180, MaxAccelDeg: 540, DeadbandDeg: 1}

// An axis stepped toward a fixed error closes it without ever passing it,
// whatever the tick, and ends within the dead band.
func TestStepNeverOvershootsAtAnyTick(t *testing.T) {
	for _, dt := range []float64{0.001, 0.01, 0.033, 0.05, 0.2, 1, 8} {
		for _, e0 := range []float64{90, -45, 3, -1.5, 0.4} {
			e, w := e0, 0.0
			for i := 0; i < 20000 && math.Abs(e) > p.DeadbandDeg; i++ {
				var deg float64
				w, deg = Step(w, e, dt, p)
				if math.Abs(deg) > math.Abs(e)+1e-9 || deg*e < 0 {
					t.Fatalf("dt %v e0 %v: turned %v with %v left", dt, e0, deg, e)
				}
				e -= deg
			}
			if math.Abs(e) > p.DeadbandDeg+1e-9 && math.Abs(e0) > p.DeadbandDeg {
				t.Fatalf("dt %v e0 %v: %v left", dt, e0, e)
			}
		}
	}
}

// A tick that comes eight seconds late turns no more than one MaxTickS
// tick could: the missed time is not turned in one jump.
func TestStepBoundsALateTick(t *testing.T) {
	w, deg := Step(0, 300, 8, p)
	if limit := p.MaxAccelDeg * MaxTickS * MaxTickS; math.Abs(deg) > limit+1e-9 || w > p.MaxAccelDeg*MaxTickS+1e-9 {
		t.Fatalf("from rest after 8 s: rate %v, turned %v (limit %v)", w, deg, limit)
	}
	w, deg = Step(p.MaxRateDeg, 300, 8, p)
	if math.Abs(deg) > p.MaxRateDeg*MaxTickS+1e-9 {
		t.Fatalf("at full rate after 8 s: turned %v", deg)
	}
	if _, deg := Step(50, 10, 0, p); deg != 0 {
		t.Fatalf("a tick of no time turned %v", deg)
	}
	if _, deg := Step(50, 10, -1, p); deg != 0 {
		t.Fatalf("a tick back in time turned %v", deg)
	}
}

// The rate grows by at most MaxAccelDeg a second and never passes
// MaxRateDeg.
func TestRateAccelerationIsBounded(t *testing.T) {
	w, dt := 0.0, 0.01
	for i := 0; i < 200; i++ {
		next := Rate(w, 1000, dt, p)
		if next-w > p.MaxAccelDeg*dt+1e-9 || next > p.MaxRateDeg+1e-9 {
			t.Fatalf("tick %d: %v -> %v", i, w, next)
		}
		w = next
	}
	if math.Abs(w-p.MaxRateDeg) > 1e-9 {
		t.Fatalf("never reached the top rate: %v", w)
	}
}

// Slowing down is at once; an error on the other side starts the turn
// back from rest, not from the rate the other way.
func TestRateSlowsAtOnceAndReversesFromRest(t *testing.T) {
	if got := Rate(150, 5, 0.01, p); got != (5-p.DeadbandDeg)*p.Response {
		t.Fatalf("slowing: %v", got)
	}
	got := Rate(150, -40, 0.01, p)
	if got > 0 || got < -p.MaxAccelDeg*0.01-1e-9 {
		t.Fatalf("reversing from 150: %v", got)
	}
}

// An error within the dead band asks for no turn.
func TestRateDeadband(t *testing.T) {
	if got := Rate(0, 0.9, 0.01, p); got != 0 {
		t.Fatalf("%v", got)
	}
	if got := Rate(0, -0.9, 0.01, p); got != 0 {
		t.Fatalf("%v", got)
	}
	if got := Deadband(-3, 1); got != -2 {
		t.Fatalf("%v", got)
	}
}

// The pixels sent add up to exactly the degrees asked for, rounded once:
// the fractions carry over.
func TestPixelsCarrySumsExactly(t *testing.T) {
	var c Pixels
	sum, deg := 0, 0.0
	for i := 0; i < 1000; i++ {
		d := 0.0137 * float64(i%7-3)
		deg += d
		sum += c.Of(d, 7.2)
	}
	if math.Abs(float64(sum)-deg*7.2) > 0.5 {
		t.Fatalf("sent %d px for %.3f degrees (%.2f px)", sum, deg, deg*7.2)
	}
	c.Reset()
	if c.Of(0.01, 7.2) != 0 {
		t.Fatal("a reset carry still sent a pixel")
	}
}
