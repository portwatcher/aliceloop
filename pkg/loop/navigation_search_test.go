package loop

import (
	"math"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/nav"
)

func TestArrivalSearchFeedbackReachesMapTracker(t *testing.T) {
	r := displacementMapRecipe()
	r.Navigation.Controls.YawPxPerDegree = 4
	r.Navigation.Controls.ProbeMS = 400
	r.Navigation.StuckThresholdDist, r.Navigation.StuckTicks = .5, 2
	r.Stages[0].Navigate.ArrivalRadius = 30
	n, err := newNavLoop(r)
	if err != nil {
		t.Fatal(err)
	}
	n.startLeg(r.Stages[0].ID, r.Stages[0].Navigate)
	frame := nav.Frame{Blocks: map[string][]bridge.TextBlock{
		"map_player": {{X: 85, Y: 85, W: 10, H: 10}},
		"bench_icon": {{X: 100, Y: 100, W: 10, H: 10}},
	}}
	if problem := n.observeMapFrame(frame, "", time.Unix(1, 0)); problem != "" {
		t.Fatal(problem)
	}
	if !n.arrived() {
		t.Fatal("fixture must be near the observed target")
	}
	// A heading already learned on the approach can calibrate this turn.
	n.tracker.Heading, n.tracker.HeadingKnown = 0, true
	cmd, ok := n.command(nil, true)
	if !ok || cmd.Choice.ID != "spiral_search_nav" {
		t.Fatalf("missing local arrival search: %+v", cmd)
	}
	n.executed(cmd.Choice, &cmd)
	if !n.stale {
		t.Fatal("arrival search reused a map fix from before moving")
	}
	frame.Blocks["map_player"][0].X += 3
	frame.Blocks["map_player"][0].Y += 4
	if problem := n.observeMapFrame(frame, cmd.Choice.ID, time.Unix(2, 0)); problem != "" {
		t.Fatal(problem)
	}
	heading := math.Atan2(4, 3) * 180 / math.Pi
	wantGain := (4 + cmd.YawPx/heading) / 2
	if !n.view.HeadingKnown || math.Abs(n.view.Heading-heading) > 1e-6 || math.Abs(n.tracker.Speed-.025) > 1e-6 || math.Abs(n.tracker.Yaw.PerDegree-wantGain) > 1e-6 {
		t.Fatalf("search feedback not applied: view=%+v tracker=%+v", n.view, n.tracker)
	}
	for i := 0; i < 2; i++ {
		cmd, _ = n.command(nil, true)
		n.executed(cmd.Choice, &cmd)
		if problem := n.observeMapFrame(frame, cmd.Choice.ID, time.Unix(int64(i+3), 0)); problem != "" {
			t.Fatal(problem)
		}
	}
	if !n.view.Stuck {
		t.Fatal("stationary search movements escaped map stuck detection")
	}
}
