package maaext

import (
	"context"
	"fmt"
	"image"
	"time"

	"github.com/portwatcher/aliceloop/pkg/calib"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/selfcal"
)

// SelfCalOutcome is the start-of-run calibration in a plan report: the
// measurement, and the profile it wrote when it updated one.
type SelfCalOutcome struct {
	selfcal.Result
	// Profile is the profile file written (Updated only).
	Profile string `json:"profile,omitempty"`
}

// selfCalKind is the evidence event of the calibration.
const selfCalKind = "AliceSelfCalibrate"

// selfCalibrate measures the camera's mouse gain before the first entry
// when the recipe asks for it (recipe.SelfCalibrate): only through the
// driver's own input, with the game in front, on a calm view before and
// after. An update is written into the machine's profile and takes effect
// for this run at once. A scene that allows no measurement keeps the
// profile and the run goes on; err is only a failure to send input or
// capture.
func (r *Runner) selfCalibrate(ctx context.Context, s *Session, b *recipe.Loaded, seq *evidence.Run) (*SelfCalOutcome, error) {
	sc := b.SelfCalibrate
	if sc == nil || !r.SelfCalibrate {
		return nil, nil
	}
	out := &SelfCalOutcome{}
	c := s.components
	known := selfcal.Known{YawPx: sc.YawPxPerDegree, PitchPx: sc.PitchPxPerDegree, HFOVDeg: sc.HFOVDeg}
	if p := c.Calibration; p != nil && p.YawPxPerDegree > 0 {
		known = selfcal.Known{YawPx: p.YawPxPerDegree, PitchPx: p.PitchPxPerDegree, InvertPitch: p.InvertPitch, HFOVDeg: p.HFOVDeg, FromProfile: true}
		if known.HFOVDeg == 0 {
			known.HFOVDeg = sc.HFOVDeg
		}
	}
	out.Known = known
	finish := func(err error) (*SelfCalOutcome, error) {
		seq.Record(evidence.Event{Kind: selfCalKind, Node: sc.When, OK: out.Outcome == selfcal.Confirmed || out.Outcome == selfcal.Updated,
			Detail: map[string]any{"outcome": out.Outcome, "reason": out.Reason, "yaw_px_per_degree": out.YawPx, "known": out.Known, "profile": out.Profile}})
		if werr := seq.WriteJSON("self_calibration.json", out); err == nil {
			err = werr
		}
		return out, err
	}
	skip := func(reason string) (*SelfCalOutcome, error) {
		out.Outcome, out.Reason = selfcal.Skipped, reason
		return finish(nil)
	}
	live := c.Live
	if live == nil {
		return skip("the controller has no direct input of its own (a Maa controller)")
	}
	if !live.Foreground() {
		// the driver brings the game to the front before an input
		if err := live.Move(ctx, 0, 0); err != nil {
			return finish(err)
		}
		time.Sleep(500 * time.Millisecond)
		if !live.Foreground() {
			return skip("the game is not in front")
		}
	}
	calm := func() (bool, error) {
		pctx, cancel := context.WithTimeout(ctx, probeTimeout)
		defer cancel()
		got, err := s.Probe(pctx, []ProbeNode{{Name: sc.When}}, false)
		return got.Hits[sc.When], err
	}
	ok, err := calm()
	if err != nil {
		return finish(fmt.Errorf("self_calibrate.when: %w", err))
	}
	if !ok {
		return skip(sc.When + " does not hold: the view is not calm (a fight, a menu, a dialogue)")
	}
	o := selfcal.Options{Mask: sc.MaskRects(), Serial: live.Serial(), Keep: func(label string, img image.Image) {
		if path, err := seq.SaveFrame(label, img); err == nil {
			seq.Record(evidence.Event{Kind: selfCalKind + ".frame", Node: sc.When, OK: true, Frame: path})
		}
	}}
	if len(b.ClientSize) == 2 {
		o.Client = image.Pt(b.ClientSize[0], b.ClientSize[1])
	}
	res, err := selfcal.Run(ctx, live, o, known)
	out.Result = res
	if err != nil {
		return finish(err)
	}
	if out.Outcome == selfcal.Updated || out.Outcome == selfcal.Confirmed {
		if ok, err := calm(); err != nil || !ok {
			// a fight or a menu came up during the turns: the frames may
			// have shown it, not the scene
			out.Outcome, out.Reason = selfcal.Skipped, sc.When+" no longer holds after the turns: the view changed meanwhile"
			return finish(err)
		}
	}
	if out.Outcome == selfcal.Updated {
		path, err := r.saveSelfCal(b.Game.ID, res, c)
		out.Profile = path
		if err != nil {
			return finish(fmt.Errorf("calibration profile: %w", err))
		}
	}
	return finish(nil)
}

// saveSelfCal writes an updated gain into the game's profile on this
// machine and hands the session the new profile.
func (r *Runner) saveSelfCal(game string, res selfcal.Result, c *Components) (string, error) {
	if game == "" {
		return "", fmt.Errorf("the recipe's game has no id")
	}
	p, _, err := calib.Load(r.CalibrationDir, game)
	if err != nil {
		return "", err
	}
	p.YawPxPerDegree = res.YawPx
	if res.PitchPx > 0 {
		p.PitchPxPerDegree = res.PitchPx
	}
	p.InvertPitch = res.InvertPitch
	how := fmt.Sprintf("self-calibrated at the start of a run on %s: whole circles of %.0f px", time.Now().Format("2006-01-02 15:04"), res.Circles[0].PxPer360)
	if len(res.Circles) > 1 {
		how += fmt.Sprintf(" and %.0f px the other way", res.Circles[1].PxPer360)
	}
	p.Note("yaw_px_per_degree", how)
	if res.PitchPx > 0 {
		p.Note("pitch_px_per_degree", fmt.Sprintf("the yaw's times the earlier pitch-to-yaw ratio %.3f", res.PitchPx/res.YawPx))
	}
	path, err := calib.Save(r.CalibrationDir, p)
	if err != nil {
		return "", err
	}
	c.Calibration = &p
	return path, nil
}
