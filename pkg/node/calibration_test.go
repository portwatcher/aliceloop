package node

import (
	"testing"

	"github.com/portwatcher/aliceloop/pkg/calib"
)

// A hud_marker leg and a fight may leave the gains to the machine's
// calibration profile, which then fills them in.
func TestMarkerAndFightTakeTheCalibration(t *testing.T) {
	p := markerLeg()
	p.Controls.YawPxPerDegree, p.Controls.PitchPxPerDegree = 0, 0
	if err := p.Validate(); err != nil {
		t.Fatalf("a marker leg without gains: %v", err)
	}
	if err := p.SeekParams().Validate(); err == nil {
		t.Fatal("a seeker without a gain validated: the leg must fail at its start")
	}
	prof := calib.Profile{Game: "aion2", YawPxPerDegree: 7, PitchPxPerDegree: 13, HFOVDeg: 70}
	if changed := p.Calibrate(prof); len(changed) != 3 || p.Target.Marker.HFOVDeg != 70 {
		t.Fatalf("changed %v", changed)
	}
	if err := p.SeekParams().Validate(); err != nil {
		t.Fatalf("calibrated: %v", err)
	}
	f := CombatParams{YawPxPerDegree: 0}
	if changed := f.Calibrate(prof); len(changed) != 3 || f.YawPxPerDegree != 7 || f.HFOVDeg != 70 || f.PitchPxPerDegree != 13 {
		t.Fatalf("fight changed %v", changed)
	}
}
