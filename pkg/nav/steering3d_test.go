package nav

import "testing"

func TestCamera3DAimsThenSwims(t *testing.T) {
	s, err := NewSteering(SteeringCamera3D, Controls{TurnToleranceDeg: 10, WalkMS: 900})
	if err != nil || s.Name() != SteeringCamera3D {
		t.Fatalf("%v %v", s, err)
	}
	view := View{PositionKnown: true, HeadingKnown: true, PitchKnown: true, DistanceKnown: true, Distance: 6}
	sit := Situation{View: view, ArrivalRadius: 1, Yaw: Gain{PerDegree: 4}, Pitch: Gain{PerDegree: 3}}

	// Far off: aim only, yaw right and pitch down (mouse down), bounded.
	sit.View.AngleError, sit.View.Pitch = 120, -20
	cmd, ok := s.Next(sit)
	if !ok || cmd.Choice.ID != "aim_target" || len(cmd.Choice.Steps) != 1 {
		t.Fatalf("aim %+v", cmd)
	}
	look := cmd.Choice.Steps[0]
	if look.DX != 240 || look.DY != 36 || cmd.YawPx != 240 || cmd.PitchInput != -36 { // 60% of 120° yaw (bounded to 60°) and of -20° pitch
		t.Fatalf("aim step %+v, yaw %v pitch %v", look, cmd.YawPx, cmd.PitchInput)
	}

	// Close enough: a small correction, then forward.
	sit.View.AngleError, sit.View.Pitch = 4, 3
	cmd, _ = s.Next(sit)
	if cmd.Choice.ID != "swim_forward" || len(cmd.Choice.Steps) != 2 || cmd.Choice.Steps[1].Key != "W" || cmd.WalkMS <= 0 || !Translates(cmd.Choice.ID) {
		t.Fatalf("swim %+v", cmd)
	}
	if cmd.Choice.Steps[0].DY != -5 {
		t.Fatalf("look up %+v", cmd.Choice.Steps[0])
	}

	// An inverted mouse pitch moves the mouse the other way.
	inv, _ := NewSteering(SteeringCamera3D, Controls{TurnToleranceDeg: 10, InvertPitch: true})
	sit.View.AngleError, sit.View.Pitch = 0, 30
	cmd, _ = inv.Next(sit)
	if cmd.Choice.ID != "aim_target" || cmd.Choice.Steps[0].DY != 54 {
		t.Fatalf("inverted %+v", cmd)
	}

	// Stuck backs off; arrived or without a pose there is nothing to do.
	sit.View.Stuck = true
	if cmd, _ = s.Next(sit); cmd.Choice.ID != "unstuck_reverse" {
		t.Fatalf("stuck %+v", cmd)
	}
	sit.View.Stuck, sit.Arrived = false, true
	if _, ok := s.Next(sit); ok {
		t.Fatal("steered after arrival")
	}
	sit.Arrived, sit.View.PositionKnown = false, false
	if _, ok := s.Next(sit); ok {
		t.Fatal("steered without a pose")
	}
}

func TestTrackerCalibratesThePitchGain(t *testing.T) {
	tr := NewTracker(TrackerConfig{}, 4)
	tr.PitchGain = Gain{PerDegree: 4, AutoFlip: true}
	tr.Observe(Fix{Pitch: 0, PitchKnown: true, HeadingKnown: true}, Observation{})
	tr.CommandedPitch(40) // asked 10° up at 4 px/°: the game turned 5°
	tr.Observe(Fix{Pitch: 5, PitchKnown: true, HeadingKnown: true}, Observation{})
	if tr.PitchGain.PerDegree != 6 || tr.Pitch != 5 {
		t.Fatalf("gain %v pitch %v", tr.PitchGain.PerDegree, tr.Pitch)
	}
	tr.CommandedPitch(30) // and an inverted mouse turns it down
	tr.Observe(Fix{Pitch: -2, PitchKnown: true, HeadingKnown: true}, Observation{})
	if tr.PitchGain.Sign != -1 {
		t.Fatalf("sign %v", tr.PitchGain.Sign)
	}
}

func TestContinuousForwardHoldsAndReleases(t *testing.T) {
	sit := Situation{View: View{PositionKnown: true, HeadingKnown: true, DistanceKnown: true, Distance: 8}, ArrivalRadius: 1, Yaw: Gain{PerDegree: 4}, Pitch: Gain{PerDegree: 4}}
	for _, name := range []string{SteeringGround, SteeringCamera3D} {
		s, _ := NewSteering(name, Controls{TurnToleranceDeg: 15, ContinuousForward: true})
		sit.View.AngleError = 6
		cmd, ok := s.Next(sit)
		steps := cmd.Choice.Steps
		if !ok || !Translates(cmd.Choice.ID) || steps[len(steps)-1] != (Step{Action: "key_down", Key: "W"}) || steps[0].Action != "mouse_move_rel" {
			t.Fatalf("%s small error: %+v", name, cmd.Choice)
		}
		sit.View.AngleError = 70
		cmd, _ = s.Next(sit)
		if steps = cmd.Choice.Steps; steps[0] != (Step{Action: "key_up", Key: "W"}) || Translates(cmd.Choice.ID) {
			t.Fatalf("%s large error: %+v", name, cmd.Choice)
		}
	}
}
