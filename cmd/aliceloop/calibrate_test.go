package main

import (
	"math"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/calib"
)

func TestCalibrationPlanIsChecked(t *testing.T) {
	ok := writeTemp(t, `{"tests":[{"name":"dive","steps":[{"action":"key_down","key":"CTRL"},{"action":"key_down","key":"F"},{"action":"wait","duration_ms":1500},{"action":"key_up","key":"F"},{"action":"key_up","key":"CTRL"}],"repeat":2}]}`)
	p, err := readCalibrationPlan(ok)
	if err != nil || p.SettleMS != 600 || len(p.Tests[0].Steps) != 5 {
		t.Fatalf("%+v %v", p, err)
	}
	for _, bad := range []string{
		`{"tests":[]}`,
		`{"tests":[{"name":"x","steps":[{"action":"click"}]}]}`,
		`{"tests":[{"name":"x","steps":[{"action":"wait","duration_ms":60000}]}]}`,
		`{"tests":[{"name":"","steps":[{"action":"wait"}]}]}`,
		`{"tests":[{"name":"x","steps":[{"action":"wait"}]}],"extra":1}`,
	} {
		if _, err := readCalibrationPlan(writeTemp(t, bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestCalibrationComparesInTheMapFrame(t *testing.T) {
	// Facing +X (yaw 90° right of -Z), moved 2 units along +X and 1 down,
	// turned 30° right and 10° down.
	r := calibrationResult{OK: true, MouseDX: 120, MouseDY: 50,
		Before: &calibrationPose{Position: []float64{0, 0, 0}, Yaw: 90, Pitch: 0},
		After:  &calibrationPose{Position: []float64{2, -1, 0}, Yaw: 120, Pitch: -10}}
	compare(&r)
	if math.Abs(r.Horizontal-2) > 1e-9 || math.Abs(r.Along-2) > 1e-9 || r.Vertical != -1 || r.Yaw != 30 || r.Pitch != -10 {
		t.Fatalf("%+v", r)
	}
	line := calibrationLine(r)
	if !strings.Contains(line, "4.0 px/° yaw") || !strings.Contains(line, "5.0 px/° pitch") {
		t.Fatalf("line %s", line)
	}
	// A test that only turned the view measures the camera's arm: a camera
	// 7 units behind the actor, turned 14°, moved along a chord of 1.71.
	swing := calibrationResult{OK: true, MouseDX: 100,
		Before: &calibrationPose{Position: []float64{0, 0, 7}, Yaw: 0},
		After:  &calibrationPose{Position: []float64{-7 * math.Sin(14*math.Pi/180), 0, 7 * math.Cos(14*math.Pi/180)}, Yaw: 14}}
	compare(&swing)
	if arm, ok := cameraArm(swing); !ok || math.Abs(arm-7) > 1e-6 || !strings.Contains(calibrationLine(swing), "camera arm 7.0") {
		t.Fatalf("camera arm %v %v: %s", arm, ok, calibrationLine(swing))
	}
	if _, ok := cameraArm(r); ok {
		t.Fatal("a test that moved the mouse both ways measures no arm")
	}
	// Across the ±180° seam the turn stays small.
	r.Before.Yaw, r.After.Yaw = 170, -170
	compare(&r)
	if r.Yaw != 20 {
		t.Fatalf("seam %v", r.Yaw)
	}
	sum := calibrationSummary([]calibrationResult{r, {Name: "lost", Miss: "lost"}})
	if !strings.Contains(sum, "lost") || !strings.Contains(sum, "+20.0") {
		t.Fatalf("summary\n%s", sum)
	}
}

// The gains and the camera's arm a calibration measured go to the game's
// profile, which follow and a run then use.
func TestCalibrationSavesTheProfile(t *testing.T) {
	dir := t.TempDir()
	swing := func(dx int, yaw float64) calibrationResult {
		r := calibrationResult{OK: true, MouseDX: dx,
			Before: &calibrationPose{Position: []float64{0, 0, 7}, Yaw: 0},
			After:  &calibrationPose{Position: []float64{-7 * math.Sin(yaw*math.Pi/180), 0, 7 * math.Cos(yaw*math.Pi/180)}, Yaw: yaw}}
		compare(&r)
		return r
	}
	pitch := calibrationResult{OK: true, MouseDY: 60,
		Before: &calibrationPose{Position: []float64{0, 0, 0}, Pitch: 0}, After: &calibrationPose{Position: []float64{0, 0, 0}, Pitch: -4.4}}
	compare(&pitch)
	rs := []calibrationResult{swing(100, 14), swing(-100, -13.9), swing(100, 14.1), pitch, {Name: "lost", Miss: "lost"}}
	yaw, pp, arm := calibrated(rs)
	if math.Abs(yaw-7.14) > 0.02 || math.Abs(pp-13.64) > 0.02 || math.Abs(arm-7) > 0.01 {
		t.Fatalf("yaw %.3f pitch %.3f arm %.3f", yaw, pp, arm)
	}
	path, what, err := saveCalibration(dir, "aion2", "/maps/clione-v2", 74.8, rs, "calibrate-x.json")
	if err != nil || !strings.Contains(what, "camera arm 7.00 in clione-v2") {
		t.Fatalf("%s %s %v", path, what, err)
	}
	p, ok, err := calib.Load(dir, "aion2")
	if err != nil || !ok || p.HFOVDeg != 74.8 || p.Arm("clione-v2") < 6.9 || p.Notes["yaw_px_per_degree"] == "" {
		t.Fatalf("%+v %v %v", p, ok, err)
	}
	// a second calibration without pitch tests keeps the pitch measured before
	if _, _, err := saveCalibration(dir, "aion2", "clione-light", 0, rs[:1], "c2"); err != nil {
		t.Fatal(err)
	}
	if p, _, _ := calib.Load(dir, "aion2"); p.PitchPxPerDegree != pp || p.HFOVDeg != 74.8 || p.Arm("clione-light") == 0 || p.Arm("clione-v2") == 0 {
		t.Fatalf("%+v", p)
	}
	if _, _, err := saveCalibration(dir, "aion2", "m", 0, []calibrationResult{{Name: "lost"}}, "c3"); err == nil {
		t.Fatal("saved nothing measured")
	}
}
