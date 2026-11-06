package follow

import (
	"math"
	"testing"
	"time"
)

func TestTurnRampsUpSmoothlyAndStopsWithoutOvershoot(t *testing.T) {
	f := &Follower{p: Params{}.withDefaults()}
	yaw, w, maxW := 0.0, 0.0, 0.0
	for i := 0; i < 300; i++ {
		next := f.rate1(w, 30-yaw, 0.01)
		if dw := next - w; dw > f.p.MaxAccelDeg*0.01+1e-9 {
			t.Fatalf("tick %d: the rate jumped by %.1f°/s", i, dw)
		}
		w = next
		maxW = math.Max(maxW, w)
		yaw += w * 0.01
		if yaw > 30+1e-9 {
			t.Fatalf("tick %d: overshot to %.2f°", i, yaw)
		}
	}
	if math.Abs(30-yaw) > f.p.DeadbandDeg+0.01 || maxW < 60 {
		t.Fatalf("ended at %.2f° with a top rate of %.0f°/s", yaw, maxW)
	}
}

func TestSprinterSpendsAndWaitsForStamina(t *testing.T) {
	p := Params{SprintS: 2, SprintRestS: 4}.withDefaults()
	s := sprinter{stamina: p.SprintS}
	at := time.Unix(0, 0)
	var on []bool
	for i := 0; i < 900; i++ { // 9 s with the way clear
		at = at.Add(10 * time.Millisecond)
		on = append(on, s.tick(at, 0.01, p, true))
	}
	if !on[0] || !on[150] || on[250] || on[500] || !on[700] {
		t.Fatalf("sprint at 0, 1.5, 2.5, 5, 7 s: %v %v %v %v %v", on[0], on[150], on[250], on[500], on[700])
	}
	// a blocked way releases the key only after it has been down a second
	s = sprinter{stamina: p.SprintS}
	at = time.Unix(0, 0)
	s.tick(at, 0.01, p, true)
	if !s.tick(at.Add(300*time.Millisecond), 0.01, p, false) || s.tick(at.Add(1100*time.Millisecond), 0.01, p, false) {
		t.Fatal("the sprint key should stay down for a second, then come up")
	}
	if (&sprinter{}).tick(at, 0.01, Params{}.withDefaults(), true) {
		t.Fatal("no stamina configured: no sprint")
	}
}

func TestTrackStraight(t *testing.T) {
	tr, err := NewTrack(teach(false), nil, 0.25)
	if err != nil {
		t.Fatal(err)
	}
	if !tr.Straight(1, 4, 25) {
		t.Fatal("the start of the taught route is straight")
	}
}
