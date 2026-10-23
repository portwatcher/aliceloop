package actuator

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestBezierAndJitterContracts(t *testing.T) {
	p := Bezier(Point{}, Point{0, 10}, Point{10, 10}, Point{10, 0}, .5)
	if p != (Point{5, 7.5}) {
		t.Fatalf("cubic midpoint=%v", p)
	}
	h := NewHumanizer(7)
	for i := 0; i < 500; i++ {
		ps := h.Curve(Point{-3, 2}, Point{12, 18}, 20)
		if ps[0] != (Point{-3, 2}) || ps[19] != (Point{12, 18}) {
			t.Fatal("curve endpoints moved")
		}
		d := h.Duration(1000)
		if d < 920*time.Millisecond || d > 1080*time.Millisecond {
			t.Fatalf("timing jitter escaped bound: %v", d)
		}
		x, y := h.Click(100, 100)
		if math.Abs(float64(x-100)) > 3 || math.Abs(float64(y-100)) > 3 {
			t.Fatal("click jitter escaped bound")
		}
	}
}
func TestRelativeCurvePreservesTotalInputAndCancellation(t *testing.T) {
	d := sim.New(nil, 4)
	runner := Runner{Driver: d, Humanizer: NewHumanizer(2)}
	if e := runner.Step(context.Background(), recipe.Step{Action: "mouse_move_rel", DX: 180, DY: 20, DurationMS: 180}); e != nil {
		t.Fatal(e)
	}
	if math.Abs(d.Heading-30) > 1e-8 {
		t.Fatalf("rounded curve lost relative motion: %v", d.Heading)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := runner.Step(ctx, recipe.Step{Action: "key_tap", Key: "SPACE"}); e != context.Canceled {
		t.Fatalf("cancelled input executed: %v", e)
	}
	_, jumps, _ := d.Report()
	if jumps != 0 {
		t.Fatal("input after cancellation")
	}
}
