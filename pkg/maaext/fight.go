package maaext

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"sync"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/calib"
	"github.com/portwatcher/aliceloop/pkg/fight"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/sight"
)

// fightStep is a fight's state about twice a second and at every change
// of phase, kept as evidence: the phase and the condition that chose it,
// what is held, what was tapped since the last step, and the state's
// fields the fight reads.
type fightStep struct {
	Elapsed float64           `json:"elapsed_s"`
	Phase   string            `json:"phase"`
	Why     string            `json:"why"`
	Hold    []string          `json:"hold,omitempty"`
	Taps    map[string]int    `json:"taps,omitempty"`
	AimDeg  float64           `json:"aim_deg,omitempty"`
	Rounds  int               `json:"rounds,omitempty"`
	Tries   int               `json:"tries,omitempty"`
	State   map[string]string `json:"state,omitempty"`
	// Since the last step: the frames captured and their mean capture
	// time, the frames the target's mark was found on, and the mouse's
	// move sent, in pixels (how fast the camera can follow, measured)
	Frames    int     `json:"frames"`
	CaptureMS float64 `json:"capture_ms,omitempty"`
	Marks     int     `json:"marks"`
	MovedPx   int     `json:"moved_px"`
	// With a detector (the block's sight), since the last step: the frames
	// it looked at and its mean time on one, the frames it failed on, and
	// the enemies on the last frame it looked at
	Sighted  int     `json:"sighted,omitempty"`
	SightMS  float64 `json:"sight_ms,omitempty"`
	SightErr int     `json:"sight_err,omitempty"`
	Foes     int     `json:"foes,omitempty"`
	// Every control tick since the last step, 10 ms apart: the mouse's
	// move in pixels and the aim the engine turned at, in tenths of a
	// degree (0 with no target in sight): how smooth the turn was
	// (2026-11-20, the owner: the camera turns in jerks)
	DX   []int `json:"dx,omitempty"`
	Aims []int `json:"aims,omitempty"`
}

// fightMeter counts what the fight's loops did between two steps.
type fightMeter struct {
	mu                   sync.Mutex
	frames, marks, moved int
	capture              time.Duration
	sighted, sightErr    int
	sight                time.Duration
	foes                 int
}

func (m *fightMeter) take() (frames int, captureMS float64, marks, moved int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	frames, marks, moved = m.frames, m.marks, m.moved
	if m.frames > 0 {
		captureMS = float64(m.capture.Microseconds()) / 1000 / float64(m.frames)
	}
	m.frames, m.marks, m.moved, m.capture = 0, 0, 0, 0
	return
}

// saw books a frame the detector looked at: how long it took and the
// enemies on it; failed, one it could not look at.
func (m *fightMeter) saw(took time.Duration, foes int, failed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if failed {
		m.sightErr++
		return
	}
	m.sighted++
	m.sight += took
	m.foes = foes
}

func (m *fightMeter) takeSight() (sighted int, sightMS float64, sightErr, foes int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sighted, sightErr, foes = m.sighted, m.sightErr, m.foes
	if m.sighted > 0 {
		sightMS = float64(m.sight.Microseconds()) / 1000 / float64(m.sighted)
	}
	m.sighted, m.sightErr, m.sight = 0, 0, 0
	return
}

// meteredLive times the captures and adds up the moves.
type meteredLive struct {
	fight.IO
	m *fightMeter
}

func (l meteredLive) Capture(ctx context.Context) (image.Image, error) {
	start := time.Now()
	img, err := l.IO.Capture(ctx)
	l.m.mu.Lock()
	l.m.frames++
	l.m.capture += time.Since(start)
	l.m.mu.Unlock()
	return img, err
}

func (l meteredLive) Move(ctx context.Context, dx, dy int) error {
	l.m.mu.Lock()
	l.m.moved += max(dx, -dx) + max(dy, -dy)
	l.m.mu.Unlock()
	return l.IO.Move(ctx, dx, dy)
}

func (l meteredLive) Foreground() bool {
	if f, ok := l.IO.(fight.Foregrounder); ok {
		return f.Foreground()
	}
	return true
}

type fightDetail struct {
	Result      fight.Result `json:"result"`
	Unconfirmed []string     `json:"unconfirmed,omitempty"`
}

// fightAction is AliceCombat with a fight block: pkg/fight's engine on
// the session's driver while the pipeline waits. Every frame the target's
// mark is measured for its bearing and the state's fields the fight reads
// are updated; the engine judges the recipe's combat block on that state.
func (c *Components) fightAction(ctx *maa.Context, arg *maa.CustomActionArg, p fight.Params) bool {
	task := arg.CurrentTaskName
	fail := func(err error) bool {
		c.record(node.Combat, task, false, nil, err, nil)
		return false
	}
	if c.Fight == nil || c.State == nil {
		return fail(errors.New("a fight block needs the recipe's combat and state blocks"))
	}
	spec := *c.Fight
	if c.Calibration != nil {
		if changed := calibrateFight(&spec, *c.Calibration); len(changed) > 0 {
			c.record(node.Combat+".calibration", task, true, map[string]any{"game": c.Calibration.Game, "changed": changed}, nil, nil)
		}
	}
	if err := spec.Validate(c.State.Spec(), p); err != nil {
		return fail(err)
	}
	prof, conds := spec.Compile(p)
	e, err := fight.New(prof)
	if err != nil {
		return fail(err)
	}
	facts := fight.NewStateFacts(c.State, conds, spec.Numbers)
	facts.SetStale(time.Duration(prof.Timing.StaleMS) * time.Millisecond)
	fields := spec.Fields(p)
	io := &maaLeg{ctx: ctx, android: c.Android}
	// the engine ends the fight at its own limit; the context is the net
	rctx, cancel := context.WithTimeout(c.context(), time.Duration(p.TimeoutMS)*time.Millisecond+5*time.Second)
	defer cancel()
	live, err := c.liveFor(io)
	if err != nil {
		return fail(err)
	}
	if !live.Foreground() {
		if err := live.Move(rctx, 0, 0); err != nil {
			return fail(err)
		}
	}
	eye := newMarkerEye(spec.Marker, c.FightClient)
	// the block's detector, started on a run's first fight and kept for it
	plates := newPlateEye(spec, c.FightClient)
	var detector *sight.Client
	if plates != nil {
		if c.Sight == nil {
			return fail(errors.New("the combat block's sight needs the detection service: set model_python in ~/.aliceloop/config.yaml"))
		}
		if detector, err = c.Sight.Client(rctx, spec.Sight.Model); err != nil {
			return fail(err)
		}
	}
	start := time.Now()
	var mu sync.Mutex // the log, between the two loops
	var lastImg image.Image
	var lastStep, lastFrame, lastCapture time.Time
	var lastPhase string
	var dxs, aims []int
	taps := map[string]int{}
	// Two rates (docs/combat.md §3): the target's mark is measured on every
	// frame, a few milliseconds of pixels; the state's readings, OCR mostly,
	// take a frame of their own on a goroutine of their own and the newest
	// frame when they are done. Read one after the other, the mark came
	// three times a second and the camera turned in jerks (live,
	// 2026-11-17).
	var reading sync.WaitGroup
	busy := make(chan struct{}, 1)
	defer reading.Wait() // the Maa context is the action's: no reading outlives it
	meter := &fightMeter{}
	// The evidence is written on a goroutine of its own: a frame a second
	// encoded as PNG in the control loop stopped the camera for a moment
	// every second (2026-11-17). A record that finds the writer behind is
	// dropped, never waited for.
	records := make(chan func(), 16)
	var writing sync.WaitGroup
	writing.Add(1)
	go func() {
		defer writing.Done()
		for rec := range records {
			rec()
		}
	}()
	defer writing.Wait()
	defer close(records)
	// The mark is read on a frame the detector looked at: its plates say
	// which marks are a target's. The detector goes on a goroutine of its
	// own with the newest frame, while the next is captured: one after the
	// other they took 85 ms a frame, 12 frames a second, and the camera
	// turned in steps (live, 2026-11-20); side by side a frame takes the
	// longer of the two. A frame the detector fails on is read as before it
	// was there, blind, and says nothing of the enemies.
	mark := func(img image.Image, at time.Time, under []image.Rectangle, gated bool) {
		if eye == nil {
			return
		}
		yaw, pitch, ok := eye.bearingUnder(img, under, gated)
		facts.SetBearing(yaw, pitch, at, ok)
		if ok {
			meter.mu.Lock()
			meter.marks++
			meter.mu.Unlock()
		}
	}
	type shot struct {
		img image.Image
		at  time.Time
	}
	shots := make(chan shot, 1) // the newest frame not yet looked at
	var sighting sync.WaitGroup
	if detector != nil {
		sighting.Add(1)
		go func() {
			defer sighting.Done()
			for s := range shots {
				boxes, took, err := detector.Detect(rctx, s.img, image.Rectangle{}, spec.Sight.Conf)
				if err != nil {
					facts.SetFoes(nil, s.at, false)
					meter.saw(0, 0, true)
					mark(s.img, s.at, nil, false)
					continue
				}
				b := s.img.Bounds()
				foes, under := plates.see(boxes, b.Dx(), b.Dy())
				facts.SetFoes(foes, s.at, true)
				meter.saw(took, len(foes), false)
				mark(s.img, s.at, under, true)
			}
		}()
	}
	opts := fight.RunOptions{
		Serial: live.Serial(),
		Facts:  facts.At,
		Perceive: func(pctx context.Context, img image.Image, at time.Time) error {
			if detector != nil {
				// a frame still waiting is older than this one: replaced
				select {
				case shots <- shot{img, at}:
				default:
					select {
					case <-shots:
					default:
					}
					shots <- shot{img, at}
				}
			} else {
				mark(img, at, nil, false)
			}
			select {
			case busy <- struct{}{}:
				reading.Add(1)
				go func() {
					defer func() { <-busy; reading.Done() }()
					c.updateStateFor(ctx, img, fields)
					facts.Frame(at)
				}()
			default:
			}
			mu.Lock()
			lastImg = img
			mu.Unlock()
			// a frame every markEvery at most: the captures share the
			// elevated helper's pipe with the input
			if wait := markEvery - time.Since(lastCapture); wait > 0 {
				time.Sleep(wait)
			}
			lastCapture = time.Now()
			return nil
		},
		OnTick: func(now time.Time, out fight.Output) {
			mu.Lock()
			for _, t := range out.Taps {
				taps[t.Key]++
			}
			dxs, aims = append(dxs, out.DX), append(aims, int(math.Round(out.Trace.AimDeg*10)))
			due := out.Trace.Phase != lastPhase || now.Sub(lastStep) >= 500*time.Millisecond
			if !due || out.Done {
				mu.Unlock()
				return
			}
			step := fightStep{Elapsed: now.Sub(start).Seconds(), Phase: out.Trace.Phase, Why: out.Trace.Why, Hold: out.Hold,
				Taps: taps, AimDeg: out.Trace.AimDeg, Rounds: out.Trace.Rounds, Tries: out.Trace.Tries, State: map[string]string{}}
			step.DX, step.Aims = dxs, aims
			taps, lastPhase, lastStep, dxs, aims = map[string]int{}, out.Trace.Phase, now, nil, nil
			// a frame a second with the steps: a boss's attacks are what
			// the next fight should dodge
			var frame image.Image
			if now.Sub(lastFrame) >= time.Second {
				frame, lastFrame = lastImg, now
			}
			mu.Unlock()
			step.Frames, step.CaptureMS, step.Marks, step.MovedPx = meter.take()
			step.Sighted, step.SightMS, step.SightErr, step.Foes = meter.takeSight()
			values := c.State.Values(c.now())
			for _, f := range fields {
				if v, ok := values[f]; ok {
					step.State[f] = v
				}
			}
			select {
			case records <- func() { c.record(node.Combat+".step", task, true, step, nil, frame) }:
			default:
			}
		},
	}
	res, err := fight.Run(rctx, e, meteredLive{IO: fightLive{live}, m: meter}, opts)
	close(shots) // Run is back: no frame comes after this
	sighting.Wait()
	ok := err == nil && (res.Fought() || res.Outcome == fight.OutcomeExit || res.Outcome == fight.OutcomeStopped ||
		res.Outcome == fight.OutcomeNoFight && p.Mode == fight.ModeDefend)
	if err == nil && !ok {
		err = fmt.Errorf("%s: %s %s", node.Combat, res.Outcome, res.Code)
	}
	mu.Lock()
	frame := lastImg
	mu.Unlock()
	c.record(node.Combat, task, ok, fightDetail{Result: res, Unconfirmed: e.Unconfirmed()}, err, frame)
	return ok
}

// markEvery is the least time between two of a fight's captures: the
// target's mark at up to 20 frames a second.
const markEvery = 50 * time.Millisecond

// fightLive is the session's driver as pkg/fight's IO (Foreground included).
type fightLive struct{ LiveInput }

// calibrateFight puts the machine's measured camera in place of the
// block's and says what it changed.
func calibrateFight(s *fight.Spec, c calib.Profile) []string {
	var out []string
	set := func(name string, v *float64, to float64) {
		if to > 0 && *v != to {
			out = append(out, fmt.Sprintf("%s %g (recipe %g)", name, to, *v))
			*v = to
		}
	}
	set("yaw_px_per_degree", &s.Camera.YawPxPerDeg, c.YawPxPerDegree)
	if c.PitchPxPerDegree > 0 {
		pitch := c.PitchPxPerDegree
		if c.InvertPitch {
			pitch = -pitch
		}
		if s.Camera.PitchPxPerDeg != pitch {
			out = append(out, fmt.Sprintf("pitch_px_per_degree %g (recipe %g)", pitch, s.Camera.PitchPxPerDeg))
			s.Camera.PitchPxPerDeg = pitch
		}
	}
	if s.Marker != nil {
		m := *s.Marker
		set("hfov_deg", &m.HFOVDeg, c.HFOVDeg)
		s.Marker = &m
	}
	return out
}
