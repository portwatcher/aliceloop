package selfcal

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/turn"
)

// IO is what a calibration needs from the game: fresh frames and relative
// mouse moves.
type IO interface {
	Capture(ctx context.Context) (image.Image, error)
	Move(ctx context.Context, dx, dy int) error
}

// Options shape a calibration.
type Options struct {
	// Client is the size masks are given in (the recipe's client_size);
	// Mask lists the boxes left out of every comparison: the HUD, the
	// chat, the character, which do not move with the scene.
	Client image.Point
	Mask   []image.Rectangle
	// SpeedDeg is the turning speed of the circle, in degrees a second by
	// the gain known so far (default 90: a circle in four seconds), slower
	// when the frames come too seldom to see the first view on five.
	SpeedDeg float64
	// Tick is the period of the mouse moves (default 10 ms); Settle the
	// wait before a frame that must show a still view (default 300 ms).
	Tick, Settle time.Duration
	// Serial makes capture and input take turns (one connection).
	Serial bool
	// Keep, when set, receives the frames worth keeping as evidence: each
	// circle's first frame and the still frame it closed on.
	Keep func(label string, img image.Image)
}

func (o Options) keep(label string, img image.Image) {
	if o.Keep != nil && img != nil {
		o.Keep(label, img)
	}
}

func (o Options) withDefaults() Options {
	if o.SpeedDeg <= 0 {
		o.SpeedDeg = 90
	}
	if o.Tick <= 0 {
		o.Tick = 10 * time.Millisecond
	}
	if o.Settle <= 0 {
		o.Settle = 300 * time.Millisecond
	}
	return o
}

// Sample is one frame of a circle: the mouse pixels sent when it was
// captured and its shift from the first frame.
type Sample struct {
	Px    float64 `json:"px"`
	DX    float64 `json:"dx"`
	DY    float64 `json:"dy"`
	NCC   float64 `json:"ncc"`
	Edge  bool    `json:"edge,omitempty"`
	Still bool    `json:"still,omitempty"`
}

// Circle is one measured turn.
type Circle struct {
	// Direction is +1 for positive mouse dx, -1 for negative.
	Direction int `json:"direction"`
	// PxPer360 is the mouse pixels of a whole turn; Coarse the estimate
	// from the frames taken while turning, before the still frames.
	PxPer360 float64 `json:"px_per_360"`
	Coarse   float64 `json:"coarse"`
	// Residual is the still frames' distance from the fitted line, in
	// comparison pixels; Slope their shift per mouse pixel.
	Residual float64 `json:"residual"`
	Slope    float64 `json:"slope"`
	// Baseline is the first frame against a second still one: the scene's
	// own noise (animation, particles).
	Baseline float64 `json:"baseline"`
	// Rejected are closures found too early to be a whole turn (a
	// symmetric hall), in mouse pixels.
	Rejected []float64 `json:"rejected,omitempty"`
	Samples  []Sample  `json:"samples"`
	Seconds  float64   `json:"seconds"`
}

// Errors a circle ends with when the scene does not allow a measurement.
var (
	ErrNoTexture = errors.New("selfcal: the view has too little texture to compare")
	ErrNoClosure = errors.New("selfcal: the view never came back to the first frame")
	ErrUnsteady  = errors.New("selfcal: the still frames do not line up (the scene moved)")
)

// maxSamples bounds the samples a circle keeps for its evidence.
const maxSamples = 400

// maxFramePeriod is the slowest frame rate a sweep works with, and
// maxSweep the longest a sweep turns: a circle takes a few seconds.
const (
	maxFramePeriod = 500 * time.Millisecond
	maxSweep       = 45 * time.Second
)

// turner sends a turn as small moves on a tick, with turn's bounded
// acceleration, and counts the pixels sent.
type turner struct {
	io  IO
	o   Options
	dmu sync.Mutex // the driver, when serial

	mu   sync.Mutex
	sent float64 // pixels sent on the axis turned, signed
	// limit caps the rate of a turn in progress, in pixels a second (0:
	// none): the sweep slows to what its frames can follow.
	limit float64
	last  image.Image // the last still frame
}

func (t *turner) setLimit(v float64) {
	t.mu.Lock()
	t.limit = v
	t.mu.Unlock()
}

func (t *turner) device(fn func() error) error {
	if t.o.Serial {
		t.dmu.Lock()
		defer t.dmu.Unlock()
	}
	return fn()
}

func (t *turner) capture(ctx context.Context) (image.Image, float64, error) {
	var img image.Image
	t.mu.Lock()
	at := t.sent
	t.mu.Unlock()
	err := t.device(func() error {
		var err error
		img, err = t.io.Capture(ctx)
		return err
	})
	return img, at, err
}

// turnTo moves the axis (dx when yaw, else dy) until target pixels have
// been sent, at up to rate pixels a second; stop, when it closes, ends the
// turn early at once. It returns the pixels sent.
// The turn closes in with a twentieth of a second's time constant: the
// still turns are a few degrees, and a sweep's rate is its cap.
func (t *turner) turnTo(ctx context.Context, yaw bool, target, rate float64, stop <-chan struct{}) (float64, error) {
	p := turn.Params{Response: 20, MaxRateDeg: rate, MaxAccelDeg: 6 * rate}
	tick := time.NewTicker(t.o.Tick)
	defer tick.Stop()
	var w float64
	var px turn.Pixels
	last := time.Now()
	for {
		t.mu.Lock()
		left := target - t.sent
		p.MaxRateDeg = rate
		if t.limit > 0 && t.limit < rate {
			p.MaxRateDeg = t.limit
		}
		t.mu.Unlock()
		if math.Abs(left) < 0.5 {
			return t.sent, nil
		}
		select {
		case <-ctx.Done():
			return t.sent, ctx.Err()
		case <-stop:
			return t.sent, nil
		case now := <-tick.C:
			dt := math.Min(now.Sub(last).Seconds(), 1.2*t.o.Tick.Seconds())
			last = now
			var d float64
			w, d = turn.Step(w, left, dt, p)
			n := px.Of(d, 1)
			if n == 0 {
				continue
			}
			dx, dy := n, 0
			if !yaw {
				dx, dy = 0, n
			}
			if err := t.device(func() error { return t.io.Move(ctx, dx, dy) }); err != nil {
				return t.sent, err
			}
			t.mu.Lock()
			t.sent += float64(n)
			t.mu.Unlock()
		}
	}
}

// still waits for the view to settle and compares a fresh frame with ref.
func (t *turner) still(ctx context.Context, ref *Gray, maxDX, maxDY int) (Sample, error) {
	select {
	case <-ctx.Done():
		return Sample{}, ctx.Err()
	case <-time.After(t.o.Settle):
	}
	img, at, err := t.capture(ctx)
	if err != nil {
		return Sample{}, err
	}
	t.last = img
	sh := Match(ref, NewGray(img, t.o.Client, t.o.Mask), maxDX, maxDY)
	return Sample{Px: at, DX: sh.DX, DY: sh.DY, NCC: sh.NCC, Edge: sh.Edge, Still: true}, nil
}

// Turn is what a circle starts from: the gain known so far (the profile's
// or the recipe's, 0 when none) and the field of view, which guard against
// a closure that comes too early.
type Turn struct {
	Direction int
	GuessPx   float64 // mouse pixels a degree known so far, or 0
	HFOVDeg   float64 // or 0
	SpeedMul  float64 // the speed's multiple of Options.SpeedDeg (default 1)
}

// MeasureCircle turns the camera one whole circle in t.Direction and
// measures its mouse pixels. The view ends where it started.
func MeasureCircle(ctx context.Context, io IO, o Options, t Turn) (*Circle, error) {
	o = o.withDefaults()
	start := time.Now()
	if t.Direction == 0 {
		t.Direction = 1
	}
	dir := float64(t.Direction)
	if t.SpeedMul <= 0 {
		t.SpeedMul = 1
	}
	tr := &turner{io: io, o: o}
	c := &Circle{Direction: t.Direction}
	defer func() { c.Seconds = time.Since(start).Seconds() }()

	img, _, err := tr.capture(ctx)
	if err != nil {
		return c, err
	}
	ref := NewGray(img, o.Client, o.Mask)
	o.keep(fmt.Sprintf("selfcal-circle%+d-first", t.Direction), img)
	maxDX, maxDY := ref.W/4, max(4, ref.H/30)
	base, err := tr.still(ctx, ref, maxDX, maxDY)
	if err != nil {
		return c, err
	}
	c.Baseline = base.NCC
	if base.NCC < 0.5 || base.Edge {
		return c, ErrNoTexture
	}
	closeNCC := math.Max(0.5, base.NCC-0.2)

	// A short probe turn: how fast the view moves per mouse pixel. With the
	// field of view it is a second estimate of the gain, biased high (near
	// things move less than the turn), and the probe gives a speed when no
	// gain is known.
	probe := 30.0
	if t.GuessPx > 0 {
		probe = 3 * t.GuessPx
	}
	if _, err := tr.turnTo(ctx, true, dir*probe, 4*probe, nil); err != nil {
		return c, err
	}
	ps, err := tr.still(ctx, ref, maxDX, maxDY)
	if err != nil {
		return c, err
	}
	c.Samples = append(c.Samples, ps)
	var period float64 // the whole turn as far as is known, in pixels
	if t.GuessPx > 0 {
		period = 360 * t.GuessPx
	}
	imgPeriod := 0.0
	if t.HFOVDeg > 0 && !ps.Edge && ps.NCC >= closeNCC && math.Abs(ps.DX) >= 0.5 {
		degPerPx := math.Abs(ps.DX) * t.HFOVDeg / float64(ref.W) / probe
		imgPeriod = 360 / degPerPx
	}
	if period == 0 {
		period = imgPeriod
	}
	if period == 0 {
		return c, measureError{"selfcal: no gain known and the probe turn did not move the view measurably"}
	}
	// the earliest a whole turn can close: half a turn is what a hall
	// symmetric front to back gives. A faster second circle (SpeedMul > 1
	// with GuessPx from the first) keeps floor tied to period, since under
	// pointer acceleration the slow probe overestimates a fast circle and
	// 0.55*imgPeriod can exceed its real 360° closure.
	floor := 0.6 * period
	if imgPeriod > 0 && !(t.GuessPx > 0 && t.SpeedMul > 1) {
		floor = math.Max(floor*0.5, 0.55*imgPeriod)
	}
	ceiling := 2.6 * period
	if imgPeriod > 0 {
		ceiling = math.Max(ceiling, 1.2*imgPeriod)
	}
	rate := o.SpeedDeg * t.SpeedMul * period / 360

	// While turning, a frame counts as the first view again well above
	// what unrelated views score (about 0.4) but below the still frames'
	// bar: the parallax of near things lowers a moving frame's match.
	sweepNCC := math.Max(0.55, base.NCC-0.35)
	// the window of the first view, in mouse pixels: the sweep turns slow
	// enough to see it on about five frames
	window := 0.0
	if !ps.Edge && math.Abs(ps.DX) >= 0.5 {
		window = float64(maxDX) / (math.Abs(ps.DX) / probe)
	}
	coarse, rejected, err := sweep(ctx, tr, ref, dir, rate, floor, ceiling, sweepNCC, window, maxDX, maxDY, c)
	c.Rejected = rejected
	if err != nil {
		return c, err
	}
	c.Coarse = coarse
	for _, r := range rejected {
		if math.Abs(coarse-2*r) < 0.04*coarse {
			return c, measureError{fmt.Sprintf("selfcal: closures at %.0f and %.0f px, one twice the other: which is the whole turn is ambiguous", r, coarse)}
		}
	}

	// still frames around the closure, the line through them at zero shift
	// the shift per pixel near the first view: the probe's still frame, else
	// the moving frames through the closure
	slope := 0.0
	if !ps.Edge && ps.NCC >= 0.5 && math.Abs(ps.DX) >= 0.5 {
		slope = ps.DX / probe // Px counts up in either direction
	}
	if slope == 0 {
		slope = samplesSlope(c.Samples, coarse, closeNCC)
	}
	if slope == 0 {
		slope = -dir * float64(ref.W) / t.hfovOr(75) * 360 / coarse
	}
	// The frames taken while turning lag the pixels sent, so the coarse
	// closure lies a few degrees beyond the true one: still frames walk it
	// in by the shift's slope (a frame too far off to compare steps back
	// three degrees: the lag only ever overshoots), then three still frames
	// half a degree apart give the line through zero shift.
	pz := coarse
	still := func(target float64) (Sample, error) {
		if _, err := tr.turnTo(ctx, true, dir*target, rate/2, nil); err != nil {
			return Sample{}, err
		}
		s, err := tr.still(ctx, ref, maxDX, maxDY)
		s.Px = math.Abs(s.Px)
		c.Samples = appendSample(c.Samples, s)
		return s, err
	}
	for i := 0; ; i++ {
		s, err := still(pz)
		if err != nil {
			return c, err
		}
		if i == 10 || pz < coarse-0.06*coarse {
			return c, ErrUnsteady
		}
		if s.Edge || s.NCC < 0.6 {
			pz -= coarse / 120
			continue
		}
		if math.Abs(s.DX) < 1.5 {
			break
		}
		pz -= s.DX / slope
	}
	half := coarse / 720
	var line []Sample
	for _, tg := range []float64{pz - half, pz + half, pz} {
		s, err := still(tg)
		if err != nil {
			return c, err
		}
		if s.Edge || s.NCC < closeNCC {
			return c, ErrUnsteady
		}
		line = append(line, s)
	}
	fit, a, res, ok := zeroCrossing(line)
	if !ok || res > 0.5 || a*slope <= 0 || math.Abs(fit-pz) > 2*half {
		return c, ErrUnsteady
	}
	pz, c.Slope, c.Residual = fit, a, res
	o.keep(fmt.Sprintf("selfcal-circle%+d-closed", t.Direction), tr.last)
	c.PxPer360 = pz
	// end on the first pose: the turn's start
	if _, err := tr.turnTo(ctx, true, dir*pz, rate/2, nil); err != nil {
		return c, err
	}
	return c, nil
}

func (t Turn) hfovOr(d float64) float64 {
	if t.HFOVDeg > 0 {
		return t.HFOVDeg
	}
	return d
}

// sweep turns on at rate while another goroutine compares frames with
// ref, until a pass through the first view closes at or beyond floor.
// It returns that closure (coarse: the frames lag the pixels sent) and
// the closures found before floor.
func sweep(ctx context.Context, tr *turner, ref *Gray, dir, rate, floor, ceiling, sweepNCC, window float64, maxDX, maxDY int, c *Circle) (float64, []float64, error) {
	defer tr.setLimit(0)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := make(chan struct{})
	moved := make(chan error, 1)
	go func() {
		_, err := tr.turnTo(ctx, true, dir*ceiling, rate, stop)
		moved <- err
	}()
	var rejected []float64
	var pass []Sample // frames inside the comparison window of the first view
	left := false
	result := func(px float64, err error) (float64, []float64, error) {
		close(stop)
		if merr := <-moved; err == nil && merr != nil && ctx.Err() == nil {
			err = merr
		}
		return px, rejected, err
	}
	var period float64 // seconds a frame takes, smoothed
	last, began := time.Now(), time.Now()
	for {
		img, at, err := tr.capture(ctx)
		if err != nil {
			return result(0, err)
		}
		px := math.Abs(at)
		sh := Match(ref, NewGray(img, tr.o.Client, tr.o.Mask), maxDX, maxDY)
		s := Sample{Px: px, DX: sh.DX, DY: sh.DY, NCC: sh.NCC, Edge: sh.Edge}
		c.Samples = appendSample(c.Samples, s)
		if now := time.Now(); window > 0 {
			dt := now.Sub(last).Seconds()
			last = now
			if period == 0 {
				period = dt
			}
			period = 0.7*period + 0.3*dt
			if period > maxFramePeriod.Seconds() {
				return result(0, measureError{fmt.Sprintf("selfcal: a frame takes %.0f ms: too slow to see the first view come back", 1000*period)})
			}
			tr.setLimit(window / 5 / period)
		}
		if time.Since(began) > maxSweep {
			return result(0, measureError{fmt.Sprintf("selfcal: no closure within %s of turning", maxSweep)})
		}
		inside := !sh.Edge && sh.NCC >= sweepNCC
		switch {
		case !left:
			left = !inside && px > 0.15*floor
		case inside:
			pass = append(pass, s)
		case len(pass) > 0:
			// a pass through the first view ended
			pc, _, _, ok := zeroCrossing(pass)
			if !ok {
				pc = pass[len(pass)/2].Px
			}
			pass = nil
			if pc >= floor {
				return result(pc, nil)
			}
			rejected = append(rejected, pc)
		}
		if px >= ceiling-1 {
			return result(0, ErrNoClosure)
		}
		select {
		case err := <-moved:
			moved <- err
			if err != nil {
				return result(0, err)
			}
		default:
		}
	}
}

// zeroCrossing fits dx = a·(px − p0) to samples by least squares and
// returns p0, the slope and the RMS residual; ok is false without two
// distinct positions or a slope.
func zeroCrossing(ss []Sample) (p0, a, res float64, ok bool) {
	if len(ss) < 2 {
		return 0, 0, 0, false
	}
	var n, sx, sy, sxx, sxy float64
	for _, s := range ss {
		n++
		sx += s.Px
		sy += s.DX
		sxx += s.Px * s.Px
		sxy += s.Px * s.DX
	}
	den := n*sxx - sx*sx
	if den < 1e-9 {
		return 0, 0, 0, false
	}
	a = (n*sxy - sx*sy) / den
	b := (sy - a*sx) / n
	if math.Abs(a) < 1e-6 {
		return 0, 0, 0, false
	}
	var ss2 float64
	for _, s := range ss {
		d := s.DX - (a*s.Px + b)
		ss2 += d * d
	}
	return -b / a, a, math.Sqrt(ss2 / n), true
}

// samplesSlope is the shift per pixel of the moving frames near px, or 0.
func samplesSlope(ss []Sample, px, minNCC float64) float64 {
	var near []Sample
	for _, s := range ss {
		if !s.Still && !s.Edge && s.NCC >= minNCC && math.Abs(s.Px-px) < 0.1*px {
			near = append(near, s)
		}
	}
	_, a, _, ok := zeroCrossing(near)
	if !ok {
		return 0
	}
	return a
}

func appendSample(ss []Sample, s Sample) []Sample {
	if len(ss) >= maxSamples {
		// keep the still frames: drop the oldest moving one
		for i := range ss {
			if !ss[i].Still {
				ss = append(ss[:i], ss[i+1:]...)
				break
			}
		}
	}
	return append(ss, s)
}
