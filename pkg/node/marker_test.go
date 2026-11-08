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
