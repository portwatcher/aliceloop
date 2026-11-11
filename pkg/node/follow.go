package node

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/follow"
	"github.com/portwatcher/aliceloop/pkg/map3d"
)

// FollowSpec is follow steering's block. A follow leg repeats the map3d
// localizer's walkthrough from the map_route target's from to its to: at
// each point of the route it turns the camera to the view the video's
// author had there, a little ahead, with the forward key down
// (docs/follow.md). The controls' yaw and pitch gains must be measured
// (aliceloop calibrate); forward and sprint are the controls' keys.
//
//	{"localizer": {"kind": "map3d", "map3d": {"map": "clione-v2", "hud": [[0.8, 0.85, 0.2, 0.15]], "hfov_deg": 74.8}},
//	 "target": {"kind": "map_route", "from": 1883},
//	 "steering": "follow", "follow": {"swim": [[1924, 1948]]},
//	 "controls": {"forward": "W", "sprint": "SHIFT", "yaw_px_per_degree": 7.2, "pitch_px_per_degree": 13.6},
//	 "arrival_radius": 1, "max_steps": 3000, "timeout_ms": 300000, "progress_timeout_ms": 20000}
type FollowSpec struct {
	// Swim lists the stretches of the route swum, as [from, to] source
	// video seconds: there the view's pitch steers the depth too. The rest
	// is walked.
	Swim [][2]float64 `json:"swim,omitempty"`
	// Fly lists the stretches flown, the same way: the pitch steers the
	// height. Where the route leaves the ground for one, TakeOff is tapped
	// once (AION 2's V); a leg that starts in the air needs the recipe to
	// have taken off.
	Fly     [][2]float64 `json:"fly,omitempty"`
	TakeOff string       `json:"take_off,omitempty"`
	// LookaheadUnits is how far ahead along the path, in map units, the
	// view is taken from (default 1.5); PitchOffsetDeg is added to the
	// author's pitch (camera settings differ between players).
	LookaheadUnits float64 `json:"lookahead_units,omitempty"`
	PitchOffsetDeg float64 `json:"pitch_offset_deg,omitempty"`
	// ArmRatio is the player's camera arm over the author's. The route is
	// the actor's path: each fix's camera is brought to the actor by the arm
	// the route measured there, times this, and a player zoomed farther out
	// than the author has a ratio above 1. Left out, the leg measures it
	// from its own fixes, starting at 1; aliceloop calibrate and follow
	// --replay print the player's arm for a leg that should start right.
	ArmRatio float64 `json:"arm_ratio,omitempty"`
	// PlayerArm is the player's camera arm in this map, from the machine's
	// calibration profile (never the recipe's): when ArmRatio is left out,
	// the leg starts measuring the ratio from it over the author's.
	PlayerArm float64 `json:"-"`
	// ApproachMaxUnits is how far off the route (map units, default 40)
	// the leg may start, or be pushed by a fight, and still walk back to it
	// before following; farther fails the leg. A route split at its fights
	// starts each leg wherever the fight before it ended.
	ApproachMaxUnits float64 `json:"approach_max_units,omitempty"`
	// Blind lists the stretches of the route, as [from, to] source video
	// seconds, where the map cannot be trusted to place a frame: an effect
	// over the whole screen (the glow of a ring flown through), a splash,
	// the water's surface. Fixes there are ignored and the actor keeps going
	// on the author's views and pace, for at most BlindS seconds (default
	// 15). The map's own check finds the stretches where its frames do not
	// localize and writes them here (docs/routemap.md).
	Blind  [][2]float64 `json:"blind,omitempty"`
	BlindS float64      `json:"blind_s,omitempty"`
	// Signals are pipeline nodes whose recognition hits only at known
	// points of the route: when one hits on a frame, the actor is at one of
	// its points.
	Signals []FollowSignal `json:"signals,omitempty"`
	// FixIntervalMS is the least time between two frames given to the
	// localizer (default 0: as fast as it answers). The follower predicts
	// its progress from the author's pace between fixes, so a fix or two a
	// second leaves the GPU to the game.
	FixIntervalMS int `json:"fix_interval_ms,omitempty"`
}

// FollowSignal is a recognition node that hits only at certain points of
// the route: At lists them as source video seconds; SigmaUnits is how far
// from the point, in map units of path, the actor may be when it hits
// (default 1).
type FollowSignal struct {
	Node       string    `json:"node"`
	At         []float64 `json:"at"`
	SigmaUnits float64   `json:"sigma_units,omitempty"`
}

func (p NavigateParams) validateFollow() error {
	if p.Localizer.Kind != LocalizerMap3D || p.Target.Kind != TargetMapRoute {
		return fmt.Errorf("%s follow steering needs the map3d localizer and the map_route target", Navigate)
	}
	if p.Localizer.Map3D.CameraArm != 0 || p.Target.Spacing != 0 {
		return fmt.Errorf("%s follow steering repeats the camera's views: it takes no camera_arm or waypoint spacing", Navigate)
	}
	c := p.Controls
	// the gains may come from the machine's calibration profile at run time
	// (calibration.go): 0 here, and the leg fails at its start without one
	if c.YawPxPerDegree < 0 || c.PitchPxPerDegree < 0 || math.IsNaN(c.YawPxPerDegree+c.PitchPxPerDegree) {
		return fmt.Errorf("%s follow steering needs the measured yaw_px_per_degree and pitch_px_per_degree (aliceloop calibrate), or 0 to take them from the machine's calibration profile", Navigate)
	}
	if c.SprintS < 0 || c.SprintS > 60 || c.SprintRestS < 0 || c.SprintRestS > 120 || math.IsNaN(c.SprintS+c.SprintRestS) {
		return fmt.Errorf("%s sprint_s must be 0–60 and sprint_rest_s 0–120", Navigate)
	}
	if f := p.Follow; f != nil {
		if f.LookaheadUnits < 0 || f.LookaheadUnits > 20 || math.Abs(f.PitchOffsetDeg) > 45 || f.ApproachMaxUnits < 0 || f.ApproachMaxUnits > 200 ||
			math.IsNaN(f.LookaheadUnits+f.PitchOffsetDeg+f.ApproachMaxUnits) {
			return fmt.Errorf("%s follow needs lookahead_units 0–20, pitch_offset_deg within ±45 and approach_max_units 0–200", Navigate)
		}
		if f.ArmRatio != 0 && !(f.ArmRatio >= 0.1 && f.ArmRatio <= 10) {
			return fmt.Errorf("%s follow arm_ratio, the player's camera arm over the author's, must be 0.1–10", Navigate)
		}
		var all [][2]float64
		for _, group := range []struct {
			name  string
			spans [][2]float64
		}{{"swim", f.Swim}, {"fly", f.Fly}} {
			for _, s := range group.spans {
				if !(s[0] >= 0 && s[1] > s[0]) || math.IsInf(s[1], 0) {
					return fmt.Errorf("%s follow %s stretch %v needs 0 <= from < to", Navigate, group.name, s)
				}
				for _, o := range all {
					if s[0] < o[1] && o[0] < s[1] {
						return fmt.Errorf("%s follow stretches %v and %v overlap", Navigate, o, s)
					}
				}
				all = append(all, s)
			}
		}
		if len(f.Fly) > 0 && f.TakeOff == "" {
			return fmt.Errorf("%s follow fly stretches need the take_off key", Navigate)
		}
		for _, s := range f.Blind {
			if !(s[0] >= 0 && s[1] > s[0]) || math.IsInf(s[1], 0) {
				return fmt.Errorf("%s follow blind stretch %v needs 0 <= from < to", Navigate, s)
			}
		}
		if f.BlindS < 0 || f.BlindS > 120 || math.IsNaN(f.BlindS) || f.FixIntervalMS < 0 || f.FixIntervalMS > 5000 {
			return fmt.Errorf("%s follow needs blind_s 0–120 and fix_interval_ms 0–5000", Navigate)
		}
		for _, sg := range f.Signals {
			if strings.TrimSpace(sg.Node) == "" || len(sg.At) == 0 || sg.SigmaUnits < 0 || sg.SigmaUnits > 50 || math.IsNaN(sg.SigmaUnits) {
				return fmt.Errorf("%s follow signal needs a node, the route seconds it happens at and sigma_units 0–50", Navigate)
			}
			for _, t := range sg.At {
				if !(t >= 0) || math.IsInf(t, 0) {
					return fmt.Errorf("%s follow signal %s: at %v is not a route second", Navigate, sg.Node, t)
				}
			}
		}
	}
	return nil
}

// NewFollower is a follow leg's follower over the map's reference route.
func (p NavigateParams) NewFollower(route []map3d.RoutePose) (*follow.Follower, error) {
	var spec FollowSpec
	if p.Follow != nil {
		spec = *p.Follow
	}
	spans := make([]follow.Span, 0, len(spec.Swim)+len(spec.Fly))
	for _, s := range spec.Swim {
		spans = append(spans, follow.Span{From: s[0], To: s[1], Mode: follow.Swim})
	}
	for _, s := range spec.Fly {
		spans = append(spans, follow.Span{From: s[0], To: s[1], Mode: follow.Fly})
	}
	track, err := follow.NewTrack(route, spans, 0.25)
	if err != nil {
		return nil, err
	}
	c := p.Controls
	sprintS := 0.0
	if c.Sprint != "" {
		sprintS = c.SprintS
		if sprintS == 0 {
			sprintS = 4
		}
	}
	if !(c.YawPxPerDegree > 0) || !(c.PitchPxPerDegree > 0) {
		return nil, fmt.Errorf("%s follow steering has no mouse gains: give yaw_px_per_degree and pitch_px_per_degree, or save a calibration "+
			"profile for the game (aliceloop calibrate MAP ... --save GAME)", Navigate)
	}
	armStart := 0.0
	if author := track.Arm(p.Target.From, p.Target.To); spec.PlayerArm > 0 && author > 0 {
		armStart = spec.PlayerArm / author
	}
	params := follow.Params{From: p.Target.From, To: p.Target.To, Lookahead: spec.LookaheadUnits,
		PitchOffsetDeg: spec.PitchOffsetDeg, ArmRatio: spec.ArmRatio, ArmStart: armStart, MaxOffset: p.Target.maxOffset(), Arrive: p.ArrivalRadius, ApproachMax: spec.ApproachMaxUnits,
		AdaptGains: true, SprintS: sprintS, SprintRestS: c.SprintRestS, Blind: spec.Blind, MaxBlindS: spec.BlindS}
	for _, sg := range spec.Signals {
		params.Signals = append(params.Signals, follow.Signal{Name: sg.Node, At: sg.At, Sigma: sg.SigmaUnits})
	}
	if p.CoastMS > 0 {
		params.CoastS = float64(p.CoastMS) / 1000
	}
	return follow.New(track, follow.Gains{YawPxPerDeg: c.YawPxPerDegree, PitchPxPerDeg: c.PitchPxPerDegree, InvertPitch: c.InvertPitch}, params)
}

// FollowKeys are a follow leg's forward and sprint keys.
func (p NavigateParams) FollowKeys() (forward, sprint, takeOff string) {
	if p.Follow != nil {
		takeOff = p.Follow.TakeOff
	}
	return p.Controls.Effective().Forward, p.Controls.Sprint, takeOff
}

// FollowSignals are the follow leg's signal nodes, in order.
func (p NavigateParams) FollowSignals() []string {
	if p.Follow == nil {
		return nil
	}
	out := make([]string, 0, len(p.Follow.Signals))
	for _, sg := range p.Follow.Signals {
		out = append(out, sg.Node)
	}
	return out
}

// FixInterval is the follow leg's fix_interval_ms as a duration.
func (p NavigateParams) FixInterval() time.Duration {
	if p.Follow == nil {
		return 0
	}
	return time.Duration(p.Follow.FixIntervalMS) * time.Millisecond
}

// ProgressTimeout is the leg's progress_timeout_ms as a duration.
func (p NavigateParams) ProgressTimeout() time.Duration {
	return time.Duration(p.ProgressTimeoutMS) * time.Millisecond
}
