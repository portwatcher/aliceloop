package node

import (
	"fmt"
	"math"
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
	// LookaheadUnits is how far ahead along the path, in map units, the
	// view is taken from (default 1.5); PitchOffsetDeg is added to the
	// author's pitch (camera settings differ between players).
	LookaheadUnits float64 `json:"lookahead_units,omitempty"`
	PitchOffsetDeg float64 `json:"pitch_offset_deg,omitempty"`
	// ApproachMaxUnits is how far off the route (map units, default 40)
	// the leg may start, or be pushed by a fight, and still walk back to it
	// before following; farther fails the leg. A route split at its fights
	// starts each leg wherever the fight before it ended.
	ApproachMaxUnits float64 `json:"approach_max_units,omitempty"`
}

func (p NavigateParams) validateFollow() error {
	if p.Localizer.Kind != LocalizerMap3D || p.Target.Kind != TargetMapRoute {
		return fmt.Errorf("%s follow steering needs the map3d localizer and the map_route target", Navigate)
	}
	if p.Localizer.Map3D.CameraArm != 0 || p.Target.Spacing != 0 {
		return fmt.Errorf("%s follow steering repeats the camera's views: it takes no camera_arm or waypoint spacing", Navigate)
	}
	c := p.Controls
	if !(c.YawPxPerDegree > 0) || !(c.PitchPxPerDegree > 0) {
		return fmt.Errorf("%s follow steering needs the measured yaw_px_per_degree and pitch_px_per_degree (aliceloop calibrate)", Navigate)
	}
	if c.SprintS < 0 || c.SprintS > 60 || c.SprintRestS < 0 || c.SprintRestS > 120 || math.IsNaN(c.SprintS+c.SprintRestS) {
		return fmt.Errorf("%s sprint_s must be 0–60 and sprint_rest_s 0–120", Navigate)
	}
	if f := p.Follow; f != nil {
		if f.LookaheadUnits < 0 || f.LookaheadUnits > 20 || math.Abs(f.PitchOffsetDeg) > 45 || f.ApproachMaxUnits < 0 || f.ApproachMaxUnits > 200 ||
			math.IsNaN(f.LookaheadUnits+f.PitchOffsetDeg+f.ApproachMaxUnits) {
			return fmt.Errorf("%s follow needs lookahead_units 0–20, pitch_offset_deg within ±45 and approach_max_units 0–200", Navigate)
		}
		for _, s := range f.Swim {
			if !(s[0] >= 0 && s[1] > s[0]) || math.IsInf(s[1], 0) {
				return fmt.Errorf("%s follow swim stretch %v needs 0 <= from < to", Navigate, s)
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
	spans := make([]follow.Span, 0, len(spec.Swim))
	for _, s := range spec.Swim {
		spans = append(spans, follow.Span{From: s[0], To: s[1], Mode: follow.Swim})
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
	params := follow.Params{From: p.Target.From, To: p.Target.To, Lookahead: spec.LookaheadUnits,
		PitchOffsetDeg: spec.PitchOffsetDeg, MaxOffset: p.Target.maxOffset(), Arrive: p.ArrivalRadius, ApproachMax: spec.ApproachMaxUnits,
		AdaptGains: true, SprintS: sprintS, SprintRestS: c.SprintRestS}
	if p.CoastMS > 0 {
		params.CoastS = float64(p.CoastMS) / 1000
	}
	return follow.New(track, follow.Gains{YawPxPerDeg: c.YawPxPerDegree, PitchPxPerDeg: c.PitchPxPerDegree, InvertPitch: c.InvertPitch}, params)
}

// FollowKeys are a follow leg's forward and sprint keys.
func (p NavigateParams) FollowKeys() (forward, sprint string) {
	return p.Controls.Effective().Forward, p.Controls.Sprint
}

// ProgressTimeout is the leg's progress_timeout_ms as a duration.
func (p NavigateParams) ProgressTimeout() time.Duration {
	return time.Duration(p.ProgressTimeoutMS) * time.Millisecond
}

