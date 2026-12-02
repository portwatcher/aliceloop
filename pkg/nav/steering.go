package nav

import (
	"fmt"
	"math"
)

// Situation is what a steering model acts on.
type Situation struct {
	View          View
	Arrived       bool
	ArrivalRadius float64
	// Speed is distance units per millisecond of forward input, when known.
	Speed float64
	// Gains convert degrees into mouse pixels (yaw, pitch) and hold
	// milliseconds (roll); the loop recalibrates them from what each command
	// achieved.
	Yaw, Pitch, Roll Gain
	// Override returns the recipe's own macro for a conventional ID, or the
	// first choice with an ID prefix ending in "_" (unstuck_), which then
	// replaces the synthesized one.
	Override func(id string) (Choice, bool)
}

// Command is one steering decision: the macro to execute, and the inputs it
// sends so the loop can compare them with what they achieved.
type Command struct {
	Choice     Choice
	YawPx      float64
	PitchInput float64
	RollMS     float64
	WalkMS     int
	// Synthesized is false when the recipe's own choice replaced the
	// steering model's macro; its inputs are then unknown.
	Synthesized bool
}

// Steering turns the remaining error into the next command. It returns
// false when there is nothing to steer, such as on arrival.
type Steering interface {
	Name() string
	Next(Situation) (Command, bool)
}

// NewSteering returns the declared model with effective controls.
func NewSteering(name string, c Controls) (Steering, error) {
	c = c.Effective()
	switch name {
	case "", SteeringGround:
		return Ground{Controls: c}, nil
	case SteeringFree6DOF:
		return Free6DOF{Controls: c}, nil
	case SteeringCamera3D:
		return Camera3D{Controls: c}, nil
	}
	return nil, fmt.Errorf("unknown steering model %q", name)
}

func clampMagnitude(v, min, max float64) float64 {
	m := math.Min(math.Max(math.Abs(v), min), max)
	return math.Copysign(m, v)
}

func hold(key string, ms int) Step {
	return Step{Action: "key_hold", Key: key, DurationMS: ms}
}

// press and release are the two halves of a hold that spans observations
// (ContinuousForward); the leg releases what is still down when it ends.
func press(key string) Step   { return Step{Action: "key_down", Key: key} }
func release(key string) Step { return Step{Action: "key_up", Key: key} }

func look(dx, dy float64) Step {
	return Step{Action: "mouse_move_rel", DX: int(math.Round(dx)), DY: int(math.Round(dy)), DurationMS: 180}
}

func command(s Situation, id, description string, steps ...Step) Command {
	return commandAs(s, id, id, description, steps...)
}

// commandAs looks the recipe up by key, which may be a prefix such as
// "unstuck_", and otherwise synthesizes the macro under id.
func commandAs(s Situation, key, id, description string, steps ...Step) Command {
	if s.Override != nil {
		if c, ok := s.Override(key); ok {
			return Command{Choice: c}
		}
	}
	return Command{Choice: Choice{ID: id, Description: description, Moves: true, Steps: steps}, Synthesized: true}
}

// walkFor is the forward hold that covers most of the remaining distance at
// the learned speed, bounded so the next fix comes soon enough to correct.
func walkFor(s Situation, c Controls) int {
	if s.Speed <= 0 || !s.View.DistanceKnown {
		return min(c.WalkMS, 2*c.ProbeMS)
	}
	ms := (s.View.Distance - s.ArrivalRadius/2) / s.Speed * .8
	return int(math.Min(math.Max(ms, 150), float64(c.WalkMS)))
}

// Ground walks with the forward key and turns the camera with relative mouse
// yaw: probe to learn the heading, turn toward the target (walking a probe
// after each turn so the next fix measures the new heading), advance, and
// jump and strafe when the displacement says the walk is blocked. Recipe
// choices named move_forward_probe, turn_left, turn_right, unstuck_*,
// ascend_*/fly_up and descend_*/fly_down replace the synthesized macros.
type Ground struct{ Controls Controls }

func (Ground) Name() string { return SteeringGround }

func (g Ground) Next(s Situation) (Command, bool) {
	c, v := g.Controls, s.View
	if s.Arrived {
		return Command{}, false
	}
	if v.Status.Target == TargetHUDMarker && !v.Status.BearingKnown {
		return command(s, "search_marker", "Yaw to find the target marker", look(s.Yaw.Input(60), 0)), true
	}
	if v.Stuck {
		return commandAs(s, "unstuck_", "unstuck_jump", "Jump and strafe around the obstacle", Step{Action: "key_tap", Key: c.Jump, Repeat: 2, IntervalMS: 150}, hold(c.StrafeRight, 400), hold(c.Forward, 400)), true
	}
	if v.PitchKnown && math.Abs(v.CameraPitch-c.LevelPitchDeg) > c.LevelToleranceDeg {
		// a camera turned to the ground or the sky sees too little to localize
		up := clampMagnitude(s.Pitch.Input(c.LevelPitchDeg-v.CameraPitch), 0, math.Abs(s.Pitch.Input(60)))
		dy := -up
		if c.InvertPitch {
			dy = up
		}
		cmd := command(s, "level_camera", fmt.Sprintf("Level the camera from %.0f° to %.0f° pitch", v.CameraPitch, c.LevelPitchDeg), look(0, dy))
		if cmd.Synthesized {
			cmd.PitchInput = up
		}
		return cmd, true
	}
	if !v.PositionKnown || !v.HeadingKnown {
		cmd := command(s, "move_forward_probe", "Walk forward briefly to measure the camera heading", hold(c.Forward, c.ProbeMS))
		cmd.WalkMS = c.ProbeMS
		return cmd, true
	}
	if z := math.Max(4, s.ArrivalRadius); s.Override != nil && math.Abs(v.Elevation) > z {
		ids := []string{"ascend_", "fly_up"}
		if v.Elevation < 0 {
			ids = []string{"descend_", "fly_down"}
		}
		for _, id := range ids {
			if choice, ok := s.Override(id); ok {
				return Command{Choice: choice}, true
			}
		}
	}
	if c.ContinuousForward {
		return g.continuous(s), true
	}
	if math.Abs(v.AngleError) > c.TurnToleranceDeg {
		dx := clampMagnitude(s.Yaw.Input(v.AngleError), 8, math.Abs(s.Yaw.Input(150)))
		id, side := "turn_right", "right"
		if v.AngleError < 0 {
			id, side = "turn_left", "left"
		}
		cmd := command(s, id, fmt.Sprintf("Turn the camera %.0f° %s toward the target, then walk", math.Abs(v.AngleError), side), look(dx, 0), hold(c.Forward, c.ProbeMS))
		if cmd.Synthesized {
			cmd.YawPx, cmd.WalkMS = dx, c.ProbeMS
		}
		return cmd, true
	}
	walk := walkFor(s, c)
	cmd := command(s, "move_forward_probe", "Walk toward the target", hold(c.Forward, walk))
	if cmd.Synthesized {
		cmd.WalkMS = walk
	}
	return cmd, true
}

// continuous walks with the forward key held across observations: a large
// error stops to face the target, a small one is corrected on the move.
func (g Ground) continuous(s Situation) Command {
	c, v := g.Controls, s.View
	if math.Abs(v.AngleError) > c.TurnToleranceDeg {
		dx := clampMagnitude(s.Yaw.Input(v.AngleError), 8, math.Abs(s.Yaw.Input(150)))
		id, side := "face_right", "right"
		if v.AngleError < 0 {
			id, side = "face_left", "left"
		}
		cmd := command(s, id, fmt.Sprintf("Stop and turn the camera %.0f° %s toward the target", math.Abs(v.AngleError), side), release(c.Forward), look(dx, 0))
		if cmd.Synthesized {
			cmd.YawPx = dx
		}
		return cmd
	}
	steps := []Step{}
	var dx float64
	if math.Abs(v.AngleError) > 2 {
		dx = s.Yaw.Input(v.AngleError)
		steps = append(steps, look(dx, 0))
	}
	cmd := command(s, "move_forward_hold", "Keep walking toward the target", append(steps, press(c.Forward))...)
	if cmd.Synthesized {
		cmd.YawPx = dx
	}
	return cmd
}

// Search is the short look-around on arrival when the expected prompt has
// not appeared yet: yaw a little and step forward.
func (g Ground) Search(s Situation) Command {
	c := g.Controls
	turn, walk := look(s.Yaw.Input(45), 0), hold(c.Forward, max(100, c.ProbeMS/2))
	cmd := commandAs(s, "spiral_search_", "spiral_search_nav", "Look around near the target for its prompt", turn, walk)
	if cmd.Synthesized {
		cmd.YawPx, cmd.WalkMS = float64(turn.DX), walk.DurationMS
	}
	return cmd
}

// Free6DOF flies by servoing the HUD marker toward the screen center with
// mouse pitch and yaw, rolls it onto the vertical axis first when roll keys
// are bound and it sits far off-axis, thrusts once it is centered, and
// reverses when the distance readout stops shrinking.
type Free6DOF struct{ Controls Controls }

func (Free6DOF) Name() string { return SteeringFree6DOF }

func (f Free6DOF) Next(s Situation) (Command, bool) {
	c, v := f.Controls, s.View
	if s.Arrived {
		return Command{}, false
	}
	if v.Stuck {
		return commandAs(s, "unstuck_", "unstuck_reverse", "Reverse and sidestep away from the obstruction", hold(c.Back, 600), hold(c.StrafeRight, 300)), true
	}
	if !v.Status.BearingKnown {
		return command(s, "search_marker", "Yaw to find the target marker", look(s.Yaw.Input(60), 0)), true
	}
	tol := c.TurnToleranceDeg
	off := math.Hypot(v.AngleError, v.Pitch)
	if off > tol {
		if c.RollLeft != "" && off > 2*tol {
			// Clockwise angle of the marker from screen-up, aligned to the
			// nearer vertical: rolling right turns the view the other way.
			phi := math.Atan2(v.AngleError, v.Pitch) * 180 / math.Pi
			align := phi
			if math.Abs(phi) > 90 {
				align = phi - math.Copysign(180, phi)
			}
			if math.Abs(align) > 30 {
				ms := clampMagnitude(s.Roll.Input(align), 40, 1500)
				key, side := c.RollRight, "right"
				if ms < 0 {
					key, side = c.RollLeft, "left"
				}
				cmd := command(s, "roll_"+side, fmt.Sprintf("Roll %s to bring the marker onto the vertical axis", side), hold(key, int(math.Abs(ms))))
				if cmd.Synthesized {
					cmd.RollMS = ms
				}
				return cmd, true
			}
		}
		dx := clampMagnitude(s.Yaw.Input(v.AngleError), 0, math.Abs(s.Yaw.Input(60)))
		up := clampMagnitude(s.Pitch.Input(v.Pitch), 0, math.Abs(s.Pitch.Input(60)))
		dy := -up
		if c.InvertPitch {
			dy = up
		}
		cmd := command(s, "aim_marker", fmt.Sprintf("Point at the marker (%.0f° yaw, %.0f° pitch)", v.AngleError, v.Pitch), look(dx, dy))
		if cmd.Synthesized {
			cmd.YawPx, cmd.PitchInput = dx, up
		}
		return cmd, true
	}
	walk := walkFor(s, c)
	cmd := command(s, "thrust_forward", "Thrust toward the centered marker", hold(c.Forward, walk))
	if cmd.Synthesized {
		cmd.WalkMS = walk
	}
	return cmd, true
}
