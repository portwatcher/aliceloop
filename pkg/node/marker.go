package node

import (
	"fmt"
	"math"

	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/seek"
)

// MarkerSpec is the hud_marker target's block: steer at a marker the game
// draws on the live screen (a quest diamond) until a node says the
// character has arrived (pkg/seek). The leg has no localizer: where the
// marker sits on the screen is all it steers by. Steering camera3d aims
// the view's pitch at the marker too (flying, swimming), ground only the
// yaw. The marker node's recognition gives the candidates (a
// TemplateMatch of the diamond, every box it finds); the one tracked is
// followed in angle space through the leg's own turns, and a new one is
// taken only after it showed in the same place on a few frames in a row.
// The leg-level progress_timeout_ms fails a leg whose marker neither grew
// nor changed direction while forward was held that long (0: never).
//
//	{"target": {"kind": "hud_marker", "marker": {"node": "Sub.Marker", "arrive": ["Sub.NextRoom"],
//	   "hfov_deg": 74.8, "aim_y": 0.38, "take_off": "V"}},
//	 "steering": "camera3d",
//	 "controls": {"forward": "W", "yaw_px_per_degree": 7.2, "pitch_px_per_degree": 13.6},
//	 "progress_timeout_ms": 20000, "timeout_ms": 60000}
type MarkerSpec struct {
	Node   string   `json:"node"`
	Arrive []string `json:"arrive"`
	// HFOVDeg is the camera's horizontal field of view (0: the default
	// 75).
	HFOVDeg float64 `json:"hfov_deg,omitempty"`
	// AimY is where on the screen the marker is held, a share of the
	// height from the top (0: the default 0.5). A third-person camera
	// looks over the character, so a marker held at the centre sits behind
	// it; a little above the centre keeps it in view.
	AimY float64 `json:"aim_y,omitempty"`
	// FaceDeg: forward is held only while the marker is this close to
	// straight ahead (0: the default 15).
	FaceDeg float64 `json:"face_deg,omitempty"`
	// CoastMS holds the course this long without the marker (0: the
	// default 1500; a flash, a wing in front); then the view turns
	// SearchDegS a second toward where it went (0: the default 45), and
	// after LostMS (0: the default 15000) the leg fails.
	CoastMS    int     `json:"coast_ms,omitempty"`
	LostMS     int     `json:"lost_ms,omitempty"`
	SearchDegS float64 `json:"search_deg_s,omitempty"`
	// TakeOff is tapped once the first frame shows the leg is not over: a
	// flight that starts on the ground (AION 2's V). Empty starts as the
	// character is.
	TakeOff string `json:"take_off,omitempty"`
}

func (p NavigateParams) validateMarker() error {
	m := p.Target.Marker
	if m == nil || !validName(m.Node) || len(m.Arrive) == 0 {
		return fmt.Errorf("%s hud_marker needs a marker block with the marker's node and the arrive nodes", Navigate)
	}
	for _, a := range m.Arrive {
		if !validName(a) {
			return fmt.Errorf("%s hud_marker arrive node %q is not a node name", Navigate, a)
		}
		if a == m.Node {
			return fmt.Errorf("%s hud_marker arrive node %q is the marker's own node: seeing the marker would end the leg", Navigate, a)
		}
	}
	if p.Localizer.Kind != "" || p.Target.Route != "" || len(p.Target.Waypoints) > 0 || p.Follow != nil {
		return fmt.Errorf("%s hud_marker steers by the marker alone: it takes no localizer, route or follow block", Navigate)
	}
	if p.Steering != "" && p.Steering != nav.SteeringGround && p.Steering != nav.SteeringCamera3D {
		return fmt.Errorf("%s hud_marker steering is ground (yaw) or camera3d (yaw and pitch), not %q", Navigate, p.Steering)
	}
	if len(p.Reflexes) > 0 {
		return fmt.Errorf("%s hud_marker legs check no reflexes: end the leg with an arrive node instead", Navigate)
	}
	// the localized legs' fields mean nothing here: refuse them rather than
	// ignore them (the marker block has its own coast_ms)
	if p.ArrivalRadius != 0 || p.StuckThreshold != 0 || p.StuckObservations != 0 || p.MaxSpeed != 0 || p.MaxSteps != 0 || p.MaxLost != 0 || p.CoastMS != 0 {
		return fmt.Errorf("%s hud_marker legs take no arrival_radius, stuck_threshold, stuck_observations, max_speed, max_steps, max_lost or leg-level coast_ms (the marker block has its own coast_ms)", Navigate)
	}
	if p.TimeoutMS < 1 || p.TimeoutMS > 3600000 || p.ProgressTimeoutMS < 0 || p.ProgressTimeoutMS > 3600000 {
		return fmt.Errorf("%s needs timeout_ms 1–3600000 and progress_timeout_ms 0–3600000", Navigate)
	}
	if math.IsNaN(m.HFOVDeg+m.AimY+m.FaceDeg+m.SearchDegS) || math.IsInf(m.HFOVDeg+m.AimY+m.FaceDeg+m.SearchDegS, 0) {
		return fmt.Errorf("%s hud_marker values must be finite numbers", Navigate)
	}
	if m.LostMS > p.TimeoutMS {
		return fmt.Errorf("%s hud_marker lost_ms %d is longer than the leg's timeout_ms %d: the leg would time out first", Navigate, m.LostMS, p.TimeoutMS)
	}
	// a gain of 0 comes from the machine's calibration profile at run time
	// (calibration.go); the leg fails at its start when neither has one
	c := p.Controls
	if c.YawPxPerDegree < 0 || c.PitchPxPerDegree < 0 || math.IsNaN(c.YawPxPerDegree+c.PitchPxPerDegree) {
		return fmt.Errorf("%s hud_marker gains must be measured (aliceloop calibrate), or 0 to take them from the machine's calibration profile", Navigate)
	}
	sp := p.SeekParams()
	if sp.YawPxPerDeg == 0 {
		sp.YawPxPerDeg = 1 // checked at the leg's start, once the profile is in
	}
	if sp.Pitch && sp.PitchPxPerDeg == 0 {
		sp.PitchPxPerDeg = 1
	}
	if err := sp.Validate(); err != nil {
		return fmt.Errorf("%s: %w", Navigate, err)
	}
	return nil
}

// SeekParams are a hud_marker leg's seeker parameters.
func (p NavigateParams) SeekParams() seek.Params {
	m, c := p.Target.Marker, p.Controls
	if m == nil {
		m = &MarkerSpec{}
	}
	return seek.Params{HFOVDeg: m.HFOVDeg, YawPxPerDeg: c.YawPxPerDegree, PitchPxPerDeg: c.PitchPxPerDegree,
		InvertPitch: c.InvertPitch, Pitch: p.Steering == nav.SteeringCamera3D, AimY: m.AimY, FaceDeg: m.FaceDeg,
		CoastMS: m.CoastMS, LostMS: m.LostMS, SearchDegS: m.SearchDegS, StallMS: p.ProgressTimeoutMS}
}
