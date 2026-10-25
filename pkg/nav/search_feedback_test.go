package nav

import (
	"math"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestArrivalSearchReportsMeasuredMotion(t *testing.T) {
	g := Ground{Controls: recipe.Controls{ProbeMS: 400}.Effective()}
	s := Situation{Yaw: Gain{PerDegree: 4}}
	cmd := g.Search(s)
	if !cmd.Synthesized || cmd.YawPx != 180 || cmd.WalkMS != 200 || !Translates(cmd.Choice.ID) {
		t.Fatalf("arrival search lost its real movement: %+v", cmd)
	}
	if steps(cmd)[0].DX != int(cmd.YawPx) || steps(cmd)[1].DurationMS != cmd.WalkMS {
		t.Fatalf("feedback differs from issued inputs: %+v", cmd)
	}
	for _, knownHeading := range []bool{false, true} {
		t.Run(map[bool]string{false: "learn heading", true: "calibrate yaw"}[knownHeading], func(t *testing.T) {
			tr := NewTracker(TrackerConfig{StuckThreshold: .5, StuckTicks: 2}, 4)
			tr.Observe(Fix{Position: recipe.Point{}, HeadingKnown: knownHeading}, Observation{Now: time.Unix(1, 0)})
			tr.Commanded(cmd.YawPx, cmd.WalkMS)
			// A measured 30-degree forward displacement after the requested
			// 45-degree turn corrects the actuator gain; it is not the request.
			position := recipe.Point{X: 2 * math.Cos(math.Pi/6), Y: 2 * math.Sin(math.Pi/6)}
			tr.Observe(Fix{Position: position}, Observation{LastAction: cmd.Choice.ID, Now: time.Unix(2, 0)})
			if !tr.HeadingKnown || math.Abs(tr.Heading-30) > .000001 || math.Abs(tr.Speed-.01) > .000001 {
				t.Fatalf("search failed to learn observed heading/speed: %+v", tr)
			}
			if knownHeading && math.Abs(tr.Yaw.PerDegree-5) > .000001 {
				t.Fatalf("search failed to calibrate measured yaw: %+v", tr.Yaw)
			}
			for i := 0; i < 2; i++ {
				tr.Commanded(cmd.YawPx, cmd.WalkMS)
				tr.Observe(Fix{Position: position}, Observation{LastAction: cmd.Choice.ID, Now: time.Unix(int64(3+i), 0)})
			}
			if !tr.Stuck || math.Abs(tr.Speed-.01) > .000001 {
				t.Fatalf("blocked searches failed to become stuck or fabricated speed: %+v", tr)
			}
		})
	}
}

func TestArrivalSearchOverrideDoesNotInventInputMetadata(t *testing.T) {
	g := Ground{Controls: recipe.Controls{}.Effective()}
	s := Situation{Yaw: Gain{PerDegree: 4}, Override: func(id string) (recipe.Choice, bool) {
		if id == "spiral_search_" {
			return recipe.Choice{ID: "spiral_search_custom", Steps: []recipe.Step{{Action: "key_tap", Key: "A"}}}, true
		}
		return recipe.Choice{}, false
	}}
	cmd := g.Search(s)
	if cmd.Synthesized || cmd.YawPx != 0 || cmd.WalkMS != 0 || Translates(cmd.Choice.ID) {
		t.Fatalf("invented forward-only metadata for custom search: %+v", cmd)
	}
	if Translates("search_marker") || Translates("unstuck_jump") {
		t.Fatal("non-forward motions became heading probes")
	}
}
