package node

import "testing"

func TestBearingComputesDirectionDistanceAndTurn(t *testing.T) {
	player := Box{X: 790, Y: 440, W: 20, H: 20}
	for _, tc := range []struct {
		to            Box
		facing        int
		bearing, turn int
	}{
		{Box{X: 790, Y: 400, W: 20, H: 20}, 0, 0, 0},
		{Box{X: 830, Y: 440, W: 20, H: 20}, 0, 90, 90},
		{Box{X: 790, Y: 480, W: 20, H: 20}, 90, 180, 90},
		{Box{X: 750, Y: 440, W: 20, H: 20}, 0, 270, -90},
		{Box{X: 810, Y: 420, W: 20, H: 20}, 350, 45, 55},
		{Box{X: 810, Y: 420, W: 20, H: 20}, 200, 45, -155},
	} {
		p := BearingParams{From: "a", To: "b", Facing: "a", Output: BearingOutputTurn}
		r, err := p.Compute(player, tc.to, tc.facing)
		if err != nil || r.Bearing != tc.bearing || r.Turn != tc.turn || r.Value != tc.turn {
			t.Errorf("to %+v facing %d: %+v %v, want bearing %d turn %d", tc.to, tc.facing, r, err, tc.bearing, tc.turn)
		}
	}
	d := BearingParams{From: "a", To: "b", Output: BearingOutputDistance}
	r, err := d.Compute(player, Box{X: 820, Y: 480, W: 20, H: 20}, 0)
	if err != nil || r.Distance != 50 || r.Value != 50 {
		t.Fatalf("distance: %+v %v", r, err)
	}
	if _, err := d.Compute(player, player, 0); err == nil {
		t.Fatal("equal centres computed a bearing")
	}
	shifted := BearingParams{From: "a", To: "b", Output: BearingOutputBearing, ToOffset: [2]int{-40, 0}}
	if r, err := shifted.Compute(player, Box{X: 790, Y: 400, W: 20, H: 20}, 0); err != nil || r.Bearing != 315 {
		t.Fatalf("offset target: %+v %v", r, err)
	}
	for _, bad := range []BearingParams{{From: "a", To: "a", Output: "bearing"}, {From: "a", To: "b", Output: "turn"},
		{From: "a", To: "b", Output: "angle"}, {From: "a", To: "b", Facing: "a", Output: "distance"}} {
		if bad.Validate() == nil {
			t.Errorf("%+v validated", bad)
		}
	}
}
