package follow

import (
	"errors"
	"math"
	"math/rand"
	"time"

	"github.com/portwatcher/aliceloop/pkg/map3d"
)

// A simulation runs a follower on a route's track against a game that
// exists only as arithmetic: a third-person game where the actor moves
// where the camera looks, as fast as the author did there times a ratio;
// the mouse turns the view at gains that differ from the calibrated ones,
// a moment late; the camera hangs behind the actor, as far as the author's
// did there unless told otherwise; the map answers each frame after a while
// with a noisy pose of the camera, with nothing on the stretches
// where it is blind, or now and then with a wrong pose.
//
// It checks what the game is not needed for: that a leg with its blind
// stretches, gains and fix interval reaches its end, and how far off the
// route it strays on the way. It knows nothing of walls, currents, stamina
// or what the map can really see; those take the game, or a recorded run
// (replay.go).

// SimOptions describe the simulated game; zero fields take SimDefaults.
type SimOptions struct {
	// PaceRatio is the actor's speed over the author's; SprintRatio how
	// much faster it sprints.
	PaceRatio, SprintRatio float64
	// GainError is how far the game's mouse gains are from the calibrated
	// ones (0.2: the game turns a fifth less per pixel).
	GainError float64
	// Arm is how far behind the actor the camera hangs, in map units (0:
	// as far as the author's did at that point of the route, times
	// ArmRatio; ArmRatio 0 is 1). A game whose arm is not the one the
	// follower takes it for shows what a wrong Params.ArmRatio costs.
	Arm, ArmRatio float64
	// FixEvery is the time between frames given to the map, Latency how
	// long its answer takes, InputDelay how long a mouse move takes.
	FixEvery, Latency, InputDelay time.Duration
	// NoiseUnits and NoiseDeg are the fix's noise (uniform, peak to peak).
	NoiseUnits, NoiseDeg float64
	// Blind lists stretches of the route, as [from, to] source seconds,
	// where the map places no frame.
	Blind [][2]float64
	// WrongEvery makes one fix in so many a wrong one (0: none).
	WrongEvery int
	// StartOffset moves the actor sideways from the route at the start,
	// StartYaw turns its view from the author's.
	StartOffset, StartYaw float64
	Seed                  int64
	// Limit ends the run (default 600 s of game time).
	Limit time.Duration
	// Record, when set, takes the run's fixes and input as a live run's
	// timeline does, to replay (replay.go).
	Record *Record
}

// SimDefaults are the options a zero field takes: the delays of the live
// runs of 2026-11-07 (a fix every 195 ms, known 150 ms after its frame).
var SimDefaults = SimOptions{PaceRatio: 1, SprintRatio: 1.5, ArmRatio: 1, FixEvery: 195 * time.Millisecond, Latency: 150 * time.Millisecond,
	InputDelay: 40 * time.Millisecond, NoiseUnits: 0.6, NoiseDeg: 2, Limit: 10 * time.Minute}

// SimResult is how a simulated run went.
type SimResult struct {
	Arrived bool    `json:"arrived"`
	Err     string  `json:"error,omitempty"`
	Seconds float64 `json:"seconds"`
	// OffsetP50 and OffsetMax are the actor's distance from the route.
	OffsetP50 float64 `json:"offset_p50"`
	OffsetMax float64 `json:"offset_max"`
	// EndGap is how far from the leg's end the run stopped, along the path.
	EndGap float64 `json:"end_gap"`
	Fixes  int     `json:"fixes"`
	Wrong  int     `json:"wrong_fixes,omitempty"`
	Gated  int     `json:"gated"`
	Pace   float64 `json:"pace"`
	// ArmRatio is the player's camera arm over the author's the follower
	// went by at the end: given, or measured on the way.
	ArmRatio float64 `json:"arm_ratio"`
	Last     Status  `json:"last"`
}

// Simulate runs the follower f, made for track with the gains g, against
// the simulated game.
func Simulate(track *Track, f *Follower, g Gains, o SimOptions) (SimResult, error) {
	d := SimDefaults
	if o.PaceRatio == 0 {
		o.PaceRatio = d.PaceRatio
	}
	if o.SprintRatio == 0 {
		o.SprintRatio = d.SprintRatio
	}
	if o.ArmRatio == 0 {
		o.ArmRatio = d.ArmRatio
	}
	if o.FixEvery == 0 {
		o.FixEvery = d.FixEvery
	}
	if o.Latency == 0 {
		o.Latency = d.Latency
	}
	if o.InputDelay == 0 {
		o.InputDelay = d.InputDelay
	}
	if o.NoiseUnits == 0 {
		o.NoiseUnits = d.NoiseUnits
	}
	if o.NoiseDeg == 0 {
		o.NoiseDeg = d.NoiseDeg
	}
	if o.Limit == 0 {
		o.Limit = d.Limit
	}
	if o.PaceRatio < 0 || o.GainError <= -1 || o.Arm < 0 || o.ArmRatio < 0 {
		return SimResult{}, errors.New("follow: the simulation needs a pace ratio, an arm and an arm ratio of at least 0 and a gain error above -1")
	}
	rng := rand.New(rand.NewSource(o.Seed))
	view := viewAxis
	// the actor starts where the author stood at the leg's start, sideways by StartOffset
	start := track.At(f.from)
	yaw, pitch := start.Yaw+o.StartYaw, start.Pitch
	right := [3]float64{math.Cos(start.Yaw * math.Pi / 180), 0, math.Sin(start.Yaw * math.Pi / 180)}
	var pos [3]float64
	for k := range pos {
		pos[k] = start.Pos[k] + o.StartOffset*right[k]
	}
	here := Projection{L: f.from}
	camera := func() [3]float64 {
		arm := o.Arm
		if arm == 0 {
			arm = o.ArmRatio * track.At(here.L).Arm
		}
		v := view(yaw, pitch)
		return [3]float64{pos[0] - arm*v[0], pos[1] - arm*v[1], pos[2] - arm*v[2]}
	}
	yawPx, pitchPx := g.YawPxPerDeg*(1+o.GainError), g.PitchPxPerDeg*(1+o.GainError)
	type move struct {
		at     time.Time
		dx, dy int
	}
	type answer struct {
		at, captured time.Time
		fix          map3d.Fix
	}
	var moves []move
	var inbox []answer
	var offsets []float64
	res := SimResult{}
	t0 := time.Unix(1_000_000, 0)
	nextFix := t0
	forward, sprint := false, false
	const step = 10 * time.Millisecond
	var last Decision
	for now := t0; now.Sub(t0) < o.Limit; now = now.Add(step) {
		// the game: the mouse moves that have arrived, then the step forward
		kept := moves[:0]
		for _, m := range moves {
			if now.Before(m.at) {
				kept = append(kept, m)
				continue
			}
			up := -m.dy
			if g.InvertPitch {
				up = m.dy
			}
			yaw += float64(m.dx) / yawPx
			pitch = math.Max(-85, math.Min(85, pitch+float64(up)/pitchPx))
		}
		moves = kept
		if pr, ok := track.Project(pos, here.L-10, here.L+20); ok {
			here = pr
		}
		at := track.At(here.L)
		if forward {
			speed := at.Pace * o.PaceRatio
			if sprint {
				speed *= o.SprintRatio
			}
			dir := view(yaw, pitch)
			if at.Mode != Swim { // on land the pitch does not steer
				dir = view(yaw, 0)
			}
			for k := range pos {
				pos[k] += dir[k] * speed * step.Seconds()
			}
		}
		offsets = append(offsets, here.Offset)
		// the map: a frame every FixEvery, its answer Latency later
		if !now.Before(nextFix) {
			nextFix = now.Add(o.FixEvery)
			fix := map3d.Fix{State: map3d.StateLost}
			blind := false
			for _, b := range o.Blind {
				blind = blind || (at.T >= b[0] && at.T < b[1])
			}
			if !blind {
				n := func(a float64) float64 { return a * (rng.Float64() - 0.5) }
				c, fw := camera(), view(yaw+n(o.NoiseDeg), pitch+n(o.NoiseDeg))
				fix = map3d.Fix{State: map3d.StateLocated, Inliers: 800, Position: []float64{c[0] + n(o.NoiseUnits), c[1] + n(o.NoiseUnits), c[2] + n(o.NoiseUnits)},
					Forward: fw[:]}
				res.Fixes++
				if o.WrongEvery > 0 && res.Fixes%o.WrongEvery == 0 {
					a := 60 + 90*rng.Float64()
					w, p := view(yaw+a, pitch), track.At(rng.Float64()*track.Length()).Camera()
					fix.Forward, fix.Position = w[:], p[:]
					res.Wrong++
				}
			}
			inbox = append(inbox, answer{at: now.Add(o.Latency), captured: now, fix: fix})
			if o.Record != nil {
				o.Record.Fixes = append(o.Record.Fixes, RecordedFix{At: now, Arrived: now.Add(o.Latency), Fix: fix})
			}
		}
		for len(inbox) > 0 && !now.Before(inbox[0].at) {
			if err := f.OnFix(inbox[0].fix, inbox[0].captured); err != nil {
				res.Err = err.Error()
				break
			}
			inbox = inbox[1:]
		}
		if res.Err != "" {
			break
		}
		// the follower
		last = f.Tick(now)
		if last.DX != 0 || last.DY != 0 {
			moves = append(moves, move{at: now.Add(o.InputDelay), dx: last.DX, dy: last.DY})
		}
		forward, sprint = last.Forward, last.Sprint
		if o.Record != nil {
			o.Record.Inputs = append(o.Record.Inputs, RecordedInput{At: now, DX: last.DX, DY: last.DY, Forward: forward, Sprint: sprint})
		}
		res.Seconds = now.Sub(t0).Seconds()
		if last.Done {
			res.Arrived = last.Err == nil
			if last.Err != nil {
				res.Err = last.Err.Error()
			}
			break
		}
	}
	if !last.Done && res.Err == "" {
		res.Err = "the time limit passed"
	}
	res.Last, res.Gated, res.Pace, res.ArmRatio = last.Status, last.Status.Gated, last.Status.Pace, f.ArmRatio()
	res.EndGap = f.to - here.L
	if len(offsets) > 0 {
		res.OffsetP50, res.OffsetMax = quantile(offsets, 0.5), quantile(offsets, 1)
	}
	return res, nil
}
