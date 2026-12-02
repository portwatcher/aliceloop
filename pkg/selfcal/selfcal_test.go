package selfcal

import (
	"context"
	"image"
	"math"
	"strings"
	"testing"
	"time"
)

// fast runs a calibration in about a second a circle.
func fast(s *scene) Options {
	return Options{Client: image.Pt(s.W, s.H), Mask: s.mask(), SpeedDeg: 240, Tick: 5 * time.Millisecond, Settle: 60 * time.Millisecond}
}

func TestMatchFindsAShiftToATenthOfAPixel(t *testing.T) {
	s := newScene()
	s.Noise = 0
	a := NewGray(s.render(0, 0), image.Point{}, s.mask())
	// 1.5° of a 75° field over 320 pixels: 6.4 comparison pixels of the far
	// panorama; near pillars move less
	b := NewGray(s.render(1.5, 0), image.Point{}, s.mask())
	sh := Match(a, b, 40, 4)
	if sh.Edge || sh.NCC < 0.8 || sh.DX > -4 || sh.DX < -8 || math.Abs(sh.DY) > 0.5 {
		t.Fatalf("%+v", sh)
	}
	if same := Match(a, a, 40, 4); math.Abs(same.DX) > 0.05 || same.NCC < 0.999 {
		t.Fatalf("a frame against itself: %+v", same)
	}
	// wide window (coarse pyramid active) and RGBA capture parity
	c := s.render(10, 0)
	wide := Match(a, NewGray(c, image.Point{}, s.mask()), 80, 6)
	if wide.Edge || wide.NCC < 0.55 || wide.DX > -30 || wide.DX < -55 || math.Abs(wide.DY) > 1.5 {
		t.Fatalf("wide shift: %+v", wide)
	}
	gray := c.(*image.Gray)
	rgba := image.NewRGBA(gray.Bounds())
	for i, v := range gray.Pix {
		rgba.Pix[4*i], rgba.Pix[4*i+1], rgba.Pix[4*i+2], rgba.Pix[4*i+3] = v, v, v, 255
	}
	wideRGBA := Match(a, NewGray(rgba, image.Point{}, s.mask()), 80, 6)
	if math.Abs(wideRGBA.DX-wide.DX) > 0.05 || math.Abs(wideRGBA.NCC-wide.NCC) > 0.005 {
		t.Fatalf("RGBA mismatch: gray=%+v rgba=%+v", wide, wideRGBA)
	}
}

// The whole circle measures the gain however the camera orbits the
// character and however much the frames lag the moves; the view ends where
// it started. No profile: the second circle confirms, the result is an
// update.
func TestRunMeasuresTheGainOfAnOrbitingCamera(t *testing.T) {
	t.Parallel()
	s := newScene()
	g := &game{s: s, Gain: 8.3, PitchGain: 15.1, Lag: 30 * time.Millisecond}
	res, err := Run(context.Background(), g, fast(s), Known{YawPx: 7.2, PitchPx: 13.6, HFOVDeg: 74.8})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != Updated || len(res.Circles) != 2 {
		t.Fatalf("%s: %s", res.Outcome, res.Reason)
	}
	if math.Abs(res.YawPx-8.3)/8.3 > 0.01 {
		t.Fatalf("yaw %.3f px a degree, want 8.3 (circles %.1f and %.1f px)", res.YawPx, res.Circles[0].PxPer360, res.Circles[1].PxPer360)
	}
	if res.InvertPitch || res.Pitch.Invert == nil {
		t.Fatalf("pitch: %+v", res.Pitch)
	}
	// the pitch follows the yaw by the recipe's ratio
	if want := res.YawPx * 13.6 / 7.2; math.Abs(res.PitchPx-want) > 1e-9 {
		t.Fatalf("pitch %.3f, want %.3f", res.PitchPx, want)
	}
	if h := math.Mod(g.heading()+720, 360); h > 0.5 && h < 359.5 {
		t.Fatalf("the view ended %.2f° from where it started", h)
	}
}

// A profile within the tolerance is confirmed with one circle; an inverted
// pitch on a profile that says otherwise is an update.
func TestRunConfirmsAProfileAndNoticesAnInvertedPitch(t *testing.T) {
	t.Parallel()
	s := newScene()
	g := &game{s: s, Gain: 8.3, PitchGain: 15.1}
	res, err := Run(context.Background(), g, fast(s), Known{YawPx: 8.0, PitchPx: 14.5, HFOVDeg: 74.8, FromProfile: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != Confirmed || len(res.Circles) != 1 || res.PitchPx != 14.5 {
		t.Fatalf("%s (%s): %d circles, pitch %.2f", res.Outcome, res.Reason, len(res.Circles), res.PitchPx)
	}
	g2 := &game{s: newScene(), Gain: 8.3, PitchGain: 15.1, Invert: true}
	res, err = Run(context.Background(), g2, fast(g2.s), Known{YawPx: 8.3, PitchPx: 15.1, HFOVDeg: 74.8, FromProfile: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != Updated || !res.InvertPitch || !strings.Contains(res.Reason, "direction") {
		t.Fatalf("%s (%s), invert %v", res.Outcome, res.Reason, res.InvertPitch)
	}
}

// A hall symmetric front to back closes after half a turn too: with the
// gain known that closure is too early, and when a later one is twice it
// the circle cannot tell which is whole and measures nothing.
func TestRunSkipsAnAmbiguousSymmetricScene(t *testing.T) {
	t.Parallel()
	s := newScene()
	s.Period, s.Pillars = 180, [][3]float64{{6, 6, 1}, {-6, -6, 1}}
	g := &game{s: s, Gain: 8.3, PitchGain: 15.1}
	res, err := Run(context.Background(), g, fast(s), Known{YawPx: 8.3, PitchPx: 15.1, HFOVDeg: 74.8, FromProfile: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != Skipped || !strings.Contains(res.Reason, "ambiguous") {
		t.Fatalf("%s: %s", res.Outcome, res.Reason)
	}
}

func TestRunSkipsAViewWithoutTexture(t *testing.T) {
	t.Parallel()
	s := newScene()
	s.Flat, s.Noise = true, 0
	res, err := Run(context.Background(), &game{s: s, Gain: 8.3, PitchGain: 15.1}, fast(s), Known{YawPx: 8.3, HFOVDeg: 74.8})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != Skipped {
		t.Fatalf("%s: %s", res.Outcome, res.Reason)
	}
}

// A gain that grows with the size of a move (the pointer's acceleration):
// the circles disagree, or, when the frame rate held both to one speed,
// the same pixels in small and large moves turn the view differently;
// nothing is updated either way.
func TestRunRejectsAGainThatDependsOnTheSpeed(t *testing.T) {
	t.Parallel()
	s := newScene()
	g := &game{s: s, Gain: 8.3, PitchGain: 15.1, Accel: 0.03}
	res, err := Run(context.Background(), g, fast(s), Known{YawPx: 7.2, HFOVDeg: 74.8})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != Rejected || !strings.Contains(res.Reason, "acceleration") {
		t.Fatalf("%s: %s", res.Outcome, res.Reason)
	}
}

// The head-on check alone: linear input passes, accelerated input fails.
func TestCheckLinearSeesThePointersAcceleration(t *testing.T) {
	t.Parallel()
	for _, accel := range []float64{0, 0.03} {
		s := newScene()
		g := &game{s: s, Gain: 8.3, PitchGain: 15.1, Accel: accel}
		l, err := CheckLinear(context.Background(), g, fast(s), 25)
		if err != nil {
			t.Fatal(err)
		}
		if l.Linear == nil || *l.Linear != (accel == 0) {
			t.Fatalf("accel %.2f: %+v", accel, l)
		}
	}
}
