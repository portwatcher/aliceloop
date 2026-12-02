package node

import (
	"fmt"

	"github.com/portwatcher/aliceloop/pkg/calib"
	"github.com/portwatcher/aliceloop/pkg/nav"
)

// A run takes the machine's calibration of the game's controls in place of
// the recipe's own values (pkg/calib): the mouse's gains, the pitch's
// inversion, the camera's field of view and, for a follow leg, the
// camera's arm in its map. A recipe may leave them out when every machine
// that runs it has a profile; the leg then fails at its start if neither
// gives one.

// Calibrate puts the profile's known values in place of the leg's and
// says which it changed, for the evidence.
func (p *NavigateParams) Calibrate(c calib.Profile) []string {
	var out []string
	set := func(name string, v *float64, to float64) {
		if to > 0 && *v != to {
			out = append(out, fmt.Sprintf("%s %g (recipe %g)", name, to, *v))
			*v = to
		}
	}
	set("yaw_px_per_degree", &p.Controls.YawPxPerDegree, c.YawPxPerDegree)
	set("pitch_px_per_degree", &p.Controls.PitchPxPerDegree, c.PitchPxPerDegree)
	if c.YawPxPerDegree > 0 && p.Controls.InvertPitch != c.InvertPitch {
		out = append(out, fmt.Sprintf("invert_pitch %v (recipe %v)", c.InvertPitch, p.Controls.InvertPitch))
		p.Controls.InvertPitch = c.InvertPitch
	}
	if m := p.Localizer.Map3D; m != nil {
		set("hfov_deg", &m.HFOVDeg, c.HFOVDeg)
		if a := c.Arm(m.Map); a > 0 && p.Steering == nav.SteeringFollow {
			if p.Follow == nil {
				p.Follow = &FollowSpec{}
			}
			p.Follow.PlayerArm = a
			out = append(out, fmt.Sprintf("camera arm %g in %s", a, m.Map))
		}
	}
	if m := p.Target.Marker; m != nil {
		set("hfov_deg", &m.HFOVDeg, c.HFOVDeg)
	}
	return out
}

// Calibrate puts the profile's known values in place of the fight's and
// says which it changed.
func (p *CombatParams) Calibrate(c calib.Profile) []string {
	var out []string
	set := func(name string, v *float64, to float64) {
		if to > 0 && *v != to {
			out = append(out, fmt.Sprintf("%s %g (recipe %g)", name, to, *v))
			*v = to
		}
	}
	set("yaw_px_per_degree", &p.YawPxPerDegree, c.YawPxPerDegree)
	set("hfov_deg", &p.HFOVDeg, c.HFOVDeg)
	if c.PitchPxPerDegree > 0 {
		set("pitch_px_per_degree", &p.PitchPxPerDegree, c.PitchPxPerDegree)
		if p.InvertPitch != c.InvertPitch {
			out = append(out, fmt.Sprintf("invert_pitch %t (recipe %t)", c.InvertPitch, p.InvertPitch))
			p.InvertPitch = c.InvertPitch
		}
	}
	return out
}
