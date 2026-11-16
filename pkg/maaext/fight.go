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
	"github.com/portwatcher/aliceloop/pkg/combat"
	"github.com/portwatcher/aliceloop/pkg/fight"
	"github.com/portwatcher/aliceloop/pkg/node"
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
	start := time.Now()
	var mu sync.Mutex // the log, between the two loops
	var lastImg image.Image
	var lastStep, lastFrame time.Time
	var lastPhase string
	taps := map[string]int{}
	opts := fight.RunOptions{
		Serial: live.Serial(),
		Facts:  facts.At,
		Perceive: func(_ context.Context, img image.Image, at time.Time) error {
			if eye != nil {
				yaw, pitch, ok := eye.bearing(img)
				facts.SetBearing(yaw, pitch, at, ok)
			}
			c.updateStateFor(ctx, img, fields)
			facts.Frame(at)
			mu.Lock()
			lastImg = img
			mu.Unlock()
			return nil
		},
		OnTick: func(now time.Time, out fight.Output) {
			mu.Lock()
			for _, t := range out.Taps {
				taps[t.Key]++
			}
			due := out.Trace.Phase != lastPhase || now.Sub(lastStep) >= 500*time.Millisecond
			if !due || out.Done {
				mu.Unlock()
				return
			}
			step := fightStep{Elapsed: now.Sub(start).Seconds(), Phase: out.Trace.Phase, Why: out.Trace.Why, Hold: out.Hold,
				Taps: taps, AimDeg: out.Trace.AimDeg, Rounds: out.Trace.Rounds, Tries: out.Trace.Tries, State: map[string]string{}}
			taps, lastPhase, lastStep = map[string]int{}, out.Trace.Phase, now
			// a frame a second with the steps: a boss's attacks are what
			// the next fight should dodge
			var frame image.Image
			if now.Sub(lastFrame) >= time.Second {
				frame, lastFrame = lastImg, now
			}
			mu.Unlock()
			values := c.State.Values(c.now())
			for _, f := range fields {
				if v, ok := values[f]; ok {
					step.State[f] = v
				}
			}
			c.record(node.Combat+".step", task, true, step, nil, frame)
		},
	}
	res, err := fight.Run(rctx, e, fightLive{live}, opts)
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

// markerEye finds the selected target's mark on a frame and gives its
// bearing. With several marks in sight it stays on the one it followed.
type markerEye struct {
	spec combat.Spec
	hfov float64
	aimY float64
	x, y float64
	has  bool
}

func newMarkerEye(m *fight.Marker, client []int) *markerEye {
	if m == nil {
		return nil
	}
	e := &markerEye{hfov: m.HFOVDeg, aimY: m.AimY}
	e.spec.MarkerColor = combat.Color{Lo: m.Color.Lo, Hi: m.Color.Hi}
	e.spec.MarkerMin = m.Min
	for _, b := range m.Boxes {
		e.spec.Marker = append(e.spec.Marker, combat.Box(b))
	}
	for _, b := range m.Ignore {
		e.spec.Ignore = append(e.spec.Ignore, combat.Box(b))
	}
	if len(client) == 2 {
		e.spec.ClientSize = [2]int{client[0], client[1]}
	}
	return e
}

// bearing is the mark's place on img as degrees off the screen's centre
// (yaw to the right) and below the line the mark is held at (pitch).
func (e *markerEye) bearing(img image.Image) (yaw, pitch float64, ok bool) {
	if e.spec.ClientSize == [2]int{} {
		b := img.Bounds()
		e.spec.ClientSize = [2]int{b.Dx(), b.Dy()}
	}
	ft := e.spec.Measure(img)
	if !ft.Marker || ft.Width == 0 {
		e.has = false
		return 0, 0, false
	}
	x, y := ft.MarkerX, ft.MarkerY
	if e.has {
		// the mark nearest the one followed, unless that one is gone: the
		// nearest the centre is another enemy's when two stand close
		best := math.Inf(1)
		for _, m := range ft.Marks {
			if d := math.Hypot(m.X-e.x, m.Y-e.y); d < best && d <= 0.15*float64(ft.Width) {
				best, x, y = d, m.X, m.Y
			}
		}
	}
	e.x, e.y, e.has = x, y, true
	w, h := float64(ft.Width), float64(ft.Height)
	focal := w / 2 / math.Tan(e.hfov*math.Pi/360)
	yaw = math.Atan((x-w/2)/focal) * 180 / math.Pi
	if e.aimY > 0 {
		pitch = math.Atan((y-e.aimY*h)/focal) * 180 / math.Pi
	}
	return yaw, pitch, true
}
