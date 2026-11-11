package node

import (
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/nav"
)

func markerLeg() NavigateParams {
	return NavigateParams{
		Target: TargetSpec{Kind: TargetHUDMarker, Marker: &MarkerSpec{Node: "Sub.Marker", Arrive: []string{"Sub.NextRoom"},
			HFOVDeg: 74.8, TakeOff: "V"}},
		Steering:  nav.SteeringCamera3D,
		Controls:  nav.Controls{YawPxPerDegree: 7.2, PitchPxPerDegree: 13.6},
		TimeoutMS: 60000,
	}
}

func TestMarkerLegValidates(t *testing.T) {
	p := markerLeg()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	s := p.SeekParams()
	if !s.Pitch || s.HFOVDeg != 74.8 || s.PitchPxPerDeg != 13.6 {
		t.Fatalf("%+v", s)
	}
	p.Steering = ""
	if err := p.Validate(); err != nil || p.SeekParams().Pitch {
		t.Fatalf("ground: %v %+v", err, p.SeekParams())
	}
	// on the ground the pitch gain is not needed; progress_timeout_ms is
	// the stall limit
	p.Controls.PitchPxPerDegree, p.ProgressTimeoutMS = 0, 20000
	if err := p.Validate(); err != nil || p.SeekParams().StallMS != 20000 {
		t.Fatalf("ground without a pitch gain: %v %+v", err, p.SeekParams())
	}
	if keys := p.Keys(); len(keys) != 1 || keys[0] != "V" {
		t.Fatalf("keys %v", keys)
	}
}

func TestMarkerLegSaysWhatIsWrong(t *testing.T) {
	for want, change := range map[string]func(*NavigateParams){
		"marker's node":            func(p *NavigateParams) { p.Target.Marker = nil },
		"arrive nodes":             func(p *NavigateParams) { p.Target.Marker.Arrive = nil },
		"no localizer":             func(p *NavigateParams) { p.Localizer.Kind = LocalizerMap3D },
		"ground (yaw) or camera3d": func(p *NavigateParams) { p.Steering = nav.SteeringFollow },
		"no reflexes":              func(p *NavigateParams) { p.Reflexes = []string{"Popup.Close"} },
		"timeout_ms":               func(p *NavigateParams) { p.TimeoutMS = 0 },
		"pixels per degree":        func(p *NavigateParams) { p.Controls.YawPxPerDegree = 0 },
		"aim_y":                    func(p *NavigateParams) { p.Target.Marker.AimY = 2 },
		"no arrival_radius":        func(p *NavigateParams) { p.ArrivalRadius = 4 },
		"max_lost":                 func(p *NavigateParams) { p.MaxLost = -1 },
		"leg-level coast_ms":       func(p *NavigateParams) { p.CoastMS = -5 },
		"max_steps":                func(p *NavigateParams) { p.MaxSteps = 99999 },
		"progress_timeout_ms":      func(p *NavigateParams) { p.ProgressTimeoutMS = -9 },
		"marker's own node":        func(p *NavigateParams) { p.Target.Marker.Arrive = []string{"Sub.Marker"} },
		"time out first":           func(p *NavigateParams) { p.Target.Marker.LostMS = 9999999 },
		"pitch_px_per_degree":      func(p *NavigateParams) { p.Controls.PitchPxPerDegree = 0 },
		"coast_ms at most lost_ms": func(p *NavigateParams) { p.Target.Marker.CoastMS = -1 },
		"search_deg_s":             func(p *NavigateParams) { p.Target.Marker.SearchDegS = -3 },
	} {
		p := markerLeg()
		change(&p)
		if err := p.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	p := markerLeg()
	p.Target.Kind = TargetRouteWaypoint
	if err := p.Validate(); err == nil || !strings.Contains(err.Error(), "marker block but target") {
		t.Errorf("a marker block on another target: %v", err)
	}
}
