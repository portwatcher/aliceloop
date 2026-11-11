package node

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/calib"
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
		"measured yaw_px_per_degree":      func(p *NavigateParams) { p.Controls.PitchPxPerDegree = -1 },
		"no camera_arm":                   func(p *NavigateParams) { p.Localizer.Map3D.CameraArm = 4 },
		"0 <= from < to":                  func(p *NavigateParams) { p.Follow.Swim = [][2]float64{{1948, 1924}} },
		"lookahead_units 0–20":            func(p *NavigateParams) { p.Follow.LookaheadUnits = 30 },
		"arm_ratio":                       func(p *NavigateParams) { p.Follow.ArmRatio = 40 },
		"sprint_s must be 0–60":           func(p *NavigateParams) { p.Controls.SprintS = 90 },
		"blind stretch":                   func(p *NavigateParams) { p.Follow.Blind = [][2]float64{{1930, 1925}} },
		"blind_s 0–120":                   func(p *NavigateParams) { p.Follow.BlindS = 500 },
		"fix_interval_ms 0–5000":          func(p *NavigateParams) { p.Follow.FixIntervalMS = 60000 },
		"signal needs a node":             func(p *NavigateParams) { p.Follow.Signals = []FollowSignal{{At: []float64{1930}}} },
		"the route seconds it happens at": func(p *NavigateParams) { p.Follow.Signals = []FollowSignal{{Node: "Ring.Glow"}} },
		"has a follow block but steering": func(p *NavigateParams) { p.Steering = nav.SteeringCamera3D },
		"need the take_off key":           func(p *NavigateParams) { p.Follow.Fly = [][2]float64{{1950, 1960}} },
		"overlap": func(p *NavigateParams) {
			p.Follow.Fly, p.Follow.TakeOff = [][2]float64{{1940, 1960}}, "V"
		},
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
	if fwd, sprint, _ := p.FollowKeys(); fwd != "W" || sprint != "SHIFT" {
		t.Fatalf("keys %q %q", fwd, sprint)
	}
	// blind stretches, signals, the fix interval and a flown stretch reach the follower and the run
	p.Follow.Blind = [][2]float64{{1924.3, 1926.4}}
	p.Follow.Signals = []FollowSignal{{Node: "Ring.Glow", At: []float64{1930, 1941}}, {Node: "Hint.Swim", At: []float64{1924.5}, SigmaUnits: 2}}
	p.Follow.FixIntervalMS = 500
	p.Follow.Fly, p.Follow.TakeOff = [][2]float64{{1950, 1970}}, "V"
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.NewFollower(route); err != nil {
		t.Fatal(err)
	}
	if s := p.FollowSignals(); len(s) != 2 || s[0] != "Ring.Glow" || s[1] != "Hint.Swim" || p.FixInterval() != 500*time.Millisecond {
		t.Fatalf("signals %v, fix interval %v", s, p.FixInterval())
	}
	if _, _, takeOff := p.FollowKeys(); takeOff != "V" {
		t.Fatalf("take-off %q", takeOff)
	}
	p.Target.From = 1990 // past the route's end
	if _, err := p.NewFollower(route); err == nil {
		t.Fatal("a from past the route's end built a follower")
	}
}

// A recipe without gains validates; the leg takes them from the machine's
// calibration profile, and fails at its start without one.
func TestFollowLegTakesTheMachinesCalibration(t *testing.T) {
	var route []map3d.RoutePose
	for i := 0; i <= 100; i++ {
		// a zigzag: the route turns, so the author's arm (3) can be measured
		y := 0.3 * math.Sin(float64(i)/4)
		f := [3]float64{math.Sin(y), 0, -math.Cos(y)}
		x := 2 * math.Cos(float64(i)/4)
		route = append(route, map3d.RoutePose{T: 1880 + float64(i)/2, Position: [3]float64{x - 3*f[0], 0, -float64(i)/2 - 3*f[2]}, Forward: f})
	}
	p := followParams()
	p.Controls.YawPxPerDegree, p.Controls.PitchPxPerDegree = 0, 0
	if err := p.Validate(); err != nil {
		t.Fatalf("a recipe without gains: %v", err)
	}
	if _, err := p.NewFollower(route); err == nil || !strings.Contains(err.Error(), "--save") {
		t.Fatalf("no gains and no profile: %v", err)
	}
	changed := p.Calibrate(calib.Profile{Game: "aion2", YawPxPerDegree: 6.5, PitchPxPerDegree: 12, HFOVDeg: 70,
		CameraArm: map[string]float64{p.Localizer.Map3D.Map: 6}})
	if len(changed) != 4 || p.Controls.YawPxPerDegree != 6.5 || p.Localizer.Map3D.HFOVDeg != 70 || p.Follow.PlayerArm != 6 {
		t.Fatalf("changed %v: %+v", changed, p.Controls)
	}
	f, err := p.NewFollower(route)
	if err != nil {
		t.Fatal(err)
	}
	// the leg starts measuring the arm ratio at the player's arm over the author's
	if r := f.ArmRatio(); r < 1.6 || r > 2.4 {
		t.Fatalf("the arm ratio starts at %.2f, want about 6/3", r)
	}
	// a profile of another map gives no arm; the recipe's own values give way to the profile's
	q := followParams()
	if changed := q.Calibrate(calib.Profile{Game: "aion2", YawPxPerDegree: 7.2, CameraArm: map[string]float64{"other": 6}}); len(changed) != 0 ||
		q.Follow.PlayerArm != 0 {
		t.Fatalf("changed %v", changed)
	}
}
