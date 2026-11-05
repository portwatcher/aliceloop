package nav

import (
	"fmt"
	"math"
)

// Camera3D steers an actor that moves where the camera looks, swimming or
// flying: it aims the camera at the goal in yaw and pitch with the mouse,
// stopping to turn while the error exceeds TurnToleranceDeg, and otherwise
// holds forward with a small correction first. It needs fixes that measure
// the camera's heading and pitch (a 3D map pose). Recipe choices named
// aim_target, swim_forward and unstuck_* replace the synthesized macros.
type Camera3D struct{ Controls Controls }

func (Camera3D) Name() string { return SteeringCamera3D }

// maxAimDeg bounds one aim, so the next fix checks it before the rest;
// aimDamping is the share of the error one aim corrects.
const (
	maxAimDeg  = 60
	aimDamping = 0.6
)

func (c3 Camera3D) Next(s Situation) (Command, bool) {
	c, v := c3.Controls, s.View
	if s.Arrived || v.Status.Arrived {
		return Command{}, false
	}
	if v.Stuck {
		return commandAs(s, "unstuck_", "unstuck_reverse", "Back off and sidestep away from the obstruction", hold(c.Back, 500), hold(c.StrafeRight, 300)), true
	}
	if !v.PositionKnown || !v.HeadingKnown {
		return Command{}, false
	}
	yaw := v.AngleError
	pitch := 0.0
	if v.PitchKnown {
		pitch = v.Pitch
	}
	aim := func(yawDeg, pitchDeg float64) (Step, float64, float64) {
		// correct part of the error per frame: the next fix checks the rest,
		// and a noisy pose does not throw the view from side to side
		yawDeg, pitchDeg = aimDamping*yawDeg, aimDamping*pitchDeg
		dx := clampMagnitude(s.Yaw.Input(yawDeg), 0, math.Abs(s.Yaw.Input(maxAimDeg)))
		up := clampMagnitude(s.Pitch.Input(pitchDeg), 0, math.Abs(s.Pitch.Input(maxAimDeg)))
		dy := -up
		if c.InvertPitch {
			dy = up
		}
		return look(dx, dy), dx, up
	}
	// Far off, stop and aim; moderately off while holding forward, keep
	// moving and correct on the way (stopping on every swing of the view
	// left the actor treading water at the surface).
	off := math.Hypot(yaw, pitch)
	if off > c.TurnToleranceDeg && !(c.ContinuousForward && off <= 2*c.TurnToleranceDeg) {
		step, dx, up := aim(yaw, pitch)
		steps := []Step{step}
		if c.ContinuousForward {
			steps = []Step{release(c.Forward), step}
		}
		cmd := command(s, "aim_target", fmt.Sprintf("Aim the camera at the next waypoint (%.0f° yaw, %.0f° pitch)", yaw, pitch), steps...)
		if cmd.Synthesized {
			cmd.YawPx, cmd.PitchInput = dx, up
		}
		return cmd, true
	}
	walk := walkFor(s, c)
	steps := []Step{}
	var dx, up float64
	if math.Hypot(yaw, pitch) > 2 {
		var step Step
		step, dx, up = aim(yaw, pitch)
		steps = append(steps, step)
	}
	if c.ContinuousForward {
		cmd := command(s, "swim_forward_hold", "Keep moving toward the waypoint the camera faces", append(steps, press(c.Forward))...)
		if cmd.Synthesized {
			cmd.YawPx, cmd.PitchInput = dx, up
		}
		return cmd, true
	}
	steps = append(steps, hold(c.Forward, walk))
	cmd := command(s, "swim_forward", "Move toward the waypoint the camera faces", steps...)
	if cmd.Synthesized {
		cmd.YawPx, cmd.PitchInput, cmd.WalkMS = dx, up, walk
	}
	return cmd, true
}
