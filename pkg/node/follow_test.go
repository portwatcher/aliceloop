package node

import (
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/map3d"
	"github.com/portwatcher/aliceloop/pkg/nav"
)

func followParams() NavigateParams {
	return NavigateParams{
		Localizer:     LocalizerSpec{Kind: LocalizerMap3D, Map3D: &Map3DSpec{Map: "clione-v2", HFOVDeg: 74.8}},
		Target:        TargetSpec{Kind: TargetMapRoute, From: 1883},
		Steering:      nav.SteeringFollow,
		Follow:        &FollowSpec{Swim: [][2]float64{{1924, 1948}}},
		Controls:      nav.Controls{Sprint: "SHIFT", YawPxPerDegree: 7.2, PitchPxPerDegree: 13.6},
		ArrivalRadius: 1, MaxSteps: 3000, TimeoutMS: 300000, ProgressTimeoutMS: 20000,
	}
}

func TestFollowLegValidates(t *testing.T) {
	if err := followParams().Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*NavigateParams){
		"map3d localizer and the map_route": func(p *NavigateParams) {
			p.Localizer = LocalizerSpec{Kind: LocalizerHUDCoords, Coords: &Reading{Name: "pos", Node: "Read", Kind: KindText}}
			p.Target = TargetSpec{Kind: TargetRouteWaypoint, Route: "r"}
		},
		"measured yaw_px_per_degree":      func(p *NavigateParams) { p.Controls.PitchPxPerDegree = 0 },
		"no camera_arm":                   func(p *NavigateParams) { p.Localizer.Map3D.CameraArm = 4 },
		"0 <= from < to":                  func(p *NavigateParams) { p.Follow.Swim = [][2]float64{{1948, 1924}} },
		"lookahead_units 0–20":            func(p *NavigateParams) { p.Follow.LookaheadUnits = 30 },
		"sprint_s must be 0–60":           func(p *NavigateParams) { p.Controls.SprintS = 90 },
		"has a follow block but steering": func(p *NavigateParams) { p.Steering = nav.SteeringCamera3D },
	}
	for want, change := range cases {
		p := followParams()
		m := *p.Localizer.Map3D
		p.Localizer.Map3D = &m
		f := *p.Follow
		p.Follow = &f
		change(&p)
		if err := p.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestFollowLegBuildsItsFollower(t *testing.T) {
	var route []map3d.RoutePose
	for i := 0; i <= 100; i++ {
		route = append(route, map3d.RoutePose{T: 1880 + float64(i), Position: [3]float64{0, 0, -float64(i)}, Forward: [3]float64{0, 0, -1}})
	}
	p := followParams()
	f, err := p.NewFollower(route)
	if err != nil || f == nil {
		t.Fatal(err)
	}
	if fwd, sprint := p.FollowKeys(); fwd != "W" || sprint != "SHIFT" {
		t.Fatalf("keys %q %q", fwd, sprint)
	}
	p.Target.From = 1990 // past the route's end
	if _, err := p.NewFollower(route); err == nil {
		t.Fatal("a from past the route's end built a follower")
	}
}
