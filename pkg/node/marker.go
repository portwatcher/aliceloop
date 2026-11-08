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
// the nearest to where it was, at first the nearest to the aim point.
//
//	{"target": {"kind": "hud_marker", "marker": {"node": "Sub.Marker", "arrive": ["Sub.NextRoom"],
//	   "hfov_deg": 74.8, "take_off": "V"}},
//	 "steering": "camera3d",
//	 "controls": {"forward": "W", "yaw_px_per_degree": 7.2, "pitch_px_per_degree": 13.6},
//	 "timeout_ms": 60000}
type MarkerSpec struct {
	Node   string   `json:"node"`
	Arrive []string `json:"arrive"`
	// HFOVDeg is the camera's horizontal field of view (default 75).
	HFOVDeg float64 `json:"hfov_deg,omitempty"`
	// AimY is where on the screen the marker is held, a share of the
	// height from the top (default 0.5).
	AimY float64 `json:"aim_y,omitempty"`
	// FaceDeg: forward is held only while the marker is this close to
	// straight ahead (default 15).
	FaceDeg float64 `json:"face_deg,omitempty"`
	// CoastMS holds the course this long without the marker (default
	// 1500: a flash, a wing in front); then the view turns SearchDegS a
	// second toward where it went (default 45), and after LostMS (default
	// 15000) the leg fails.
	CoastMS    int     `json:"coast_ms,omitempty"`
	LostMS     int     `json:"lost_ms,omitempty"`
	SearchDegS float64 `json:"search_deg_s,omitempty"`
	// TakeOff is tapped once before the leg: a flight that starts on the
	// ground (AION 2's V). Empty starts as the character is.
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
	if p.TimeoutMS < 1 || p.TimeoutMS > 3600000 || math.IsNaN(m.HFOVDeg+m.AimY+m.FaceDeg+m.SearchDegS) {
		return fmt.Errorf("%s needs timeout_ms 1–3600000", Navigate)
	}
	if err := p.SeekParams().Validate(); err != nil {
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
		CoastMS: m.CoastMS, LostMS: m.LostMS, SearchDegS: m.SearchDegS}
}
