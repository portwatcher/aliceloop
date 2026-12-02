package maaext

import (
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/calib"
	"github.com/portwatcher/aliceloop/pkg/selfcal"
)

// An update keeps what the profile knew besides the gains (the field of
// view, the camera arms), notes how it was measured and takes effect for
// the session at once.
func TestSelfCalUpdateWritesTheProfile(t *testing.T) {
	dir := t.TempDir()
	if _, err := calib.Save(dir, calib.Profile{Game: "aion2", YawPxPerDegree: 7.2, PitchPxPerDegree: 13.6, HFOVDeg: 74.8, CameraArm: map[string]float64{"clione-v2": 7}}); err != nil {
		t.Fatal(err)
	}
	r := &Runner{CalibrationDir: dir}
	c := &Components{}
	res := selfcal.Result{Outcome: selfcal.Updated, YawPx: 8.3, PitchPx: 15.68, InvertPitch: true,
		Circles: []*selfcal.Circle{{PxPer360: 2988}, {PxPer360: 2990}}}
	path, err := r.saveSelfCal("aion2", res, c)
	if err != nil {
		t.Fatal(err)
	}
	p, ok, err := calib.Load(dir, "aion2")
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if p.YawPxPerDegree != 8.3 || p.PitchPxPerDegree != 15.68 || !p.InvertPitch || p.HFOVDeg != 74.8 || p.Arm("clione-v2") != 7 {
		t.Fatalf("%+v", p)
	}
	if !strings.Contains(p.Notes["yaw_px_per_degree"], "2988 px and 2990 px") || c.Calibration == nil || c.Calibration.YawPxPerDegree != 8.3 || !strings.HasSuffix(path, "aion2.json") {
		t.Fatalf("notes %v, session %+v, path %s", p.Notes, c.Calibration, path)
	}
	if _, err := r.saveSelfCal("", res, c); err == nil {
		t.Fatal("a game without an id was saved")
	}
}
