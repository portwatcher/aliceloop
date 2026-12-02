package selfcal

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"
)

// Known is what is known before the calibration: the machine's profile,
// or else the recipe's own values (FromProfile false), 0 for unknown.
type Known struct {
	YawPx       float64 `json:"yaw_px_per_degree,omitempty"`
	PitchPx     float64 `json:"pitch_px_per_degree,omitempty"`
	InvertPitch bool    `json:"invert_pitch,omitempty"`
	HFOVDeg     float64 `json:"hfov_deg,omitempty"`
	FromProfile bool    `json:"from_profile,omitempty"`
}

// Outcomes of a calibration.
const (
	// Confirmed: the profile's gain holds (within Tolerance); nothing is
	// written.
	Confirmed = "confirmed"
	// Updated: a new gain, measured twice in opposite directions at two
	// speeds with the same result, to be written into the profile.
	Updated = "updated"
	// Rejected: the two circles disagree; the profile is kept.
	Rejected = "rejected"
	// Skipped: the scene allowed no measurement; the profile is kept.
	Skipped = "skipped"
)

// Tolerance is how far a measured gain may lie from the profile's and
// still confirm it; Agreement how close the two circles of an update
// must come.
const (
	Tolerance = 0.10
	Agreement = 0.02
)

// PitchCheck is the pitch's direction test: a short look down (positive
// mouse dy unless inverted) and back.
type PitchCheck struct {
	Px  int     `json:"px"`
	DY  float64 `json:"dy"`
	NCC float64 `json:"ncc"`
	// Invert is whether a positive mouse dy looks up; nil when the view
	// did not move clearly.
	Invert *bool `json:"invert,omitempty"`
}

// Result is a calibration, for the run's evidence and the profile.
type Result struct {
	Outcome string `json:"outcome"`
	Reason  string `json:"reason,omitempty"`
	Known   Known  `json:"known"`
	// YawPx is the gain measured (the mean of both circles when there were
	// two); PitchPx follows it by the known pitch-to-yaw ratio (0 when no
	// ratio is known); InvertPitch is measured, or the known one.
	YawPx       float64     `json:"yaw_px_per_degree,omitempty"`
	PitchPx     float64     `json:"pitch_px_per_degree,omitempty"`
	InvertPitch bool        `json:"invert_pitch"`
	Circles     []*Circle   `json:"circles,omitempty"`
	Pitch       *PitchCheck `json:"pitch,omitempty"`
	Linear      *Linearity  `json:"linear,omitempty"`
	Seconds     float64     `json:"seconds"`
}

// Run calibrates: one circle, the pitch's direction, and when the gain
// differs from the profile's (or there is none) a second circle the other
// way round, faster, which must agree before the result is an update: one
// bad measurement never replaces a good profile, and a gain that depends on
// the turn's speed (the pointer's acceleration) shows as a disagreement.
// err is only a failure to capture or send input; a scene that allows no
// measurement is Skipped with its reason.
func Run(ctx context.Context, io IO, o Options, k Known) (Result, error) {
	start := time.Now()
	res := Result{Known: k, InvertPitch: k.InvertPitch}
	defer func() { res.Seconds = time.Since(start).Seconds() }()
	first, err := MeasureCircle(ctx, io, o, Turn{Direction: 1, GuessPx: k.YawPx, HFOVDeg: k.HFOVDeg})
	res.Circles = append(res.Circles, first)
	if err != nil {
		return res, skip(&res, err)
	}
	yaw := first.PxPer360 / 360
	res.YawPx = yaw

	pitchPx := k.PitchPx
	if pitchPx <= 0 {
		pitchPx = yaw
	}
	pc, err := CheckPitch(ctx, io, o, int(math.Round(5*pitchPx)))
	res.Pitch = pc
	if err != nil {
		return res, err
	}
	if pc.Invert != nil {
		res.InvertPitch = *pc.Invert
	}
	res.PitchPx = scaledPitch(k, yaw)
	pitchSame := pc.Invert == nil || *pc.Invert == k.InvertPitch
	if k.FromProfile && k.YawPx > 0 && math.Abs(yaw-k.YawPx)/k.YawPx <= Tolerance && pitchSame {
		res.Outcome = Confirmed
		res.YawPx, res.PitchPx, res.InvertPitch = yaw, k.PitchPx, k.InvertPitch
		return res, nil
	}

	second, err := MeasureCircle(ctx, io, o, Turn{Direction: -1, GuessPx: yaw, HFOVDeg: k.HFOVDeg, SpeedMul: 1.5})
	res.Circles = append(res.Circles, second)
	if err != nil {
		res.Outcome, res.Reason = Rejected, "the second circle failed: "+err.Error()
		return res, ioError(err)
	}
	yaw2 := second.PxPer360 / 360
	if d := math.Abs(yaw-yaw2) / yaw; d > Agreement {
		res.Outcome = Rejected
		res.Reason = fmt.Sprintf("the circles disagree: %.3f and %.3f px a degree (%.1f %%; the second turned the other way, 1.5 times as fast: the pointer's acceleration would show so)",
			yaw, yaw2, 100*d)
		return res, nil
	}
	// The second circle's speed may be capped by the frame rate like the
	// first's, so the speed is also tested head on: the same pixels in
	// small moves and in a few large ones must turn the view as far.
	lin, err := CheckLinear(ctx, io, o, int(math.Round(3*yaw)))
	res.Linear = lin
	if err != nil {
		return res, err
	}
	if lin.Linear != nil && !*lin.Linear {
		res.Outcome = Rejected
		res.Reason = fmt.Sprintf("the same %d px turned the view %.2f px in small moves and %.2f px in large ones: the pointer's acceleration is on (the game does not read raw input)",
			lin.Px, lin.SlowDX, lin.FastDX)
		return res, nil
	}
	res.YawPx = (yaw + yaw2) / 2
	res.PitchPx = scaledPitch(k, res.YawPx)
	res.Outcome = Updated
	switch {
	case !k.FromProfile:
		res.Reason = "no profile on this machine"
	case k.YawPx <= 0:
		res.Reason = "the profile has no yaw gain"
	case !pitchSame:
		res.Reason = "the pitch's direction changed"
	default:
		res.Reason = fmt.Sprintf("the gain moved %.1f %% from the profile's %.3f", 100*(res.YawPx-k.YawPx)/k.YawPx, k.YawPx)
	}
	return res, nil
}

// scaledPitch is the pitch gain that follows yaw by the known ratio of the
// two, or 0 when the ratio is unknown.
func scaledPitch(k Known, yaw float64) float64 {
	if k.YawPx > 0 && k.PitchPx > 0 {
		return yaw * k.PitchPx / k.YawPx
	}
	return 0
}

// skip records a measurement the scene did not allow; an input or capture
// failure stays an error.
func skip(res *Result, err error) error {
	res.Outcome, res.Reason = Skipped, err.Error()
	return ioError(err)
}

// ioError keeps the errors that are not the scene's.
func ioError(err error) error {
	var me measureError
	switch {
	case err == nil, errors.As(err, &me), errors.Is(err, ErrNoTexture), errors.Is(err, ErrNoClosure), errors.Is(err, ErrUnsteady):
		return nil
	}
	return err
}

// measureError is a circle the scene did not allow, with its own text.
type measureError struct{ msg string }

func (e measureError) Error() string { return e.msg }

// CheckPitch looks px mouse pixels along +dy and back, and reads from the
// view's vertical shift which way that looked. The view ends where it was.
func CheckPitch(ctx context.Context, io IO, o Options, px int) (*PitchCheck, error) {
	o = o.withDefaults()
	if px < 4 {
		px = 4
	}
	pc := &PitchCheck{Px: px}
	tr := &turner{io: io, o: o}
	img, _, err := tr.capture(ctx)
	if err != nil {
		return pc, err
	}
	ref := NewGray(img, o.Client, o.Mask)
	rate := float64(px) * 2 // half a second each way
	if _, err := tr.turnTo(ctx, false, float64(px), rate, nil); err != nil {
		return pc, err
	}
	s, err := tr.still(ctx, ref, ref.W/40, ref.H/4)
	if err != nil {
		return pc, err
	}
	pc.DY, pc.NCC = s.DY, s.NCC
	if _, err := tr.turnTo(ctx, false, 0, rate, nil); err != nil {
		return pc, err
	}
	// looking down moves the scene up the screen: content at y-DY with DY < 0
	if !s.Edge && s.NCC >= 0.5 && math.Abs(s.DY) >= 1.5 {
		inv := s.DY > 0
		pc.Invert = &inv
	}
	return pc, nil
}

// Linearity compares one turn sent two ways: SlowDX is the view's shift
// after px pixels in moves of a pixel or two, FastDX after the same px in
// three moves.
type Linearity struct {
	Px     int     `json:"px"`
	SlowDX float64 `json:"slow_dx"`
	FastDX float64 `json:"fast_dx"`
	// Linear is nil when either frame could not be compared.
	Linear *bool `json:"linear,omitempty"`
}

// linearTolerance is how far the two shifts may differ: 3 % of the shift,
// and never less than a third of a comparison pixel.
const linearTolerance = 0.03

// CheckLinear turns px pixels of yaw slowly and back, then fast and back,
// and compares the view's shift each time from the same pose.
func CheckLinear(ctx context.Context, io IO, o Options, px int) (*Linearity, error) {
	o = o.withDefaults()
	if px < 8 {
		px = 8
	}
	l := &Linearity{Px: px}
	tr := &turner{io: io, o: o}
	img, _, err := tr.capture(ctx)
	if err != nil {
		return l, err
	}
	ref := NewGray(img, o.Client, o.Mask)
	maxDX, maxDY := ref.W/4, max(4, ref.H/30)
	slowRate := 1.5 / o.Tick.Seconds() // a pixel and a half a tick
	if _, err := tr.turnTo(ctx, true, float64(px), slowRate, nil); err != nil {
		return l, err
	}
	slow, err := tr.still(ctx, ref, maxDX, maxDY)
	if err != nil {
		return l, err
	}
	if _, err := tr.turnTo(ctx, true, 0, slowRate, nil); err != nil {
		return l, err
	}
	burst := func(sign int) error {
		left := px
		for i := 3; i > 0; i-- {
			n := left / i
			left -= n
			if err := tr.device(func() error { return io.Move(ctx, sign*n, 0) }); err != nil {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(o.Tick):
			}
		}
		return nil
	}
	if err := burst(1); err != nil {
		return l, err
	}
	fast, err := tr.still(ctx, ref, maxDX, maxDY)
	if err != nil {
		return l, err
	}
	// back the same way, so a nonlinear turn ends where it began
	if err := burst(-1); err != nil {
		return l, err
	}
	l.SlowDX, l.FastDX = slow.DX, fast.DX
	if slow.Edge || fast.Edge || slow.NCC < 0.5 || fast.NCC < 0.5 || math.Abs(slow.DX) < 2 {
		return l, nil
	}
	ok := math.Abs(slow.DX-fast.DX) <= math.Max(1.0/3, linearTolerance*math.Abs(slow.DX))
	l.Linear = &ok
	return l, nil
}
