package recipe

import (
	"strings"
	"testing"
)

func TestSelfCalibrateValidates(t *testing.T) {
	base := func() Recipe {
		r := MenuChain()
		r.ClientSize = []int{1280, 720}
		r.SelfCalibrate = &SelfCalibrate{When: "Done", Mask: [][4]int{{0, 600, 1280, 120}}, YawPxPerDegree: 7.2, HFOVDeg: 75}
		return r
	}
	r := base()
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := r.SelfCalibrate.MaskRects(); len(got) != 1 || got[0].Max.Y != 720 {
		t.Fatalf("%v", got)
	}
	for want, bad := range map[string]func(*SelfCalibrate){
		"is not defined":    func(s *SelfCalibrate) { s.When = "Nope" },
		"yaw_px_per_degree": func(s *SelfCalibrate) { s.YawPxPerDegree, s.HFOVDeg = 0, 0 },
		"hfov_deg":          func(s *SelfCalibrate) { s.HFOVDeg = 200 },
		"gains":             func(s *SelfCalibrate) { s.PitchPxPerDegree = -1 },
		"beyond the client": func(s *SelfCalibrate) { s.Mask = [][4]int{{1200, 0, 100, 10}} },
		"w and h":           func(s *SelfCalibrate) { s.Mask = [][4]int{{0, 0, 0, 10}} },
	} {
		r := base()
		bad(r.SelfCalibrate)
		if err := r.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
