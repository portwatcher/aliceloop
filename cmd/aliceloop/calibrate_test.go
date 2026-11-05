package main

import (
	"math"
	"strings"
	"testing"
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
