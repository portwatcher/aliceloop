package loop

import (
	"context"
	"errors"
	"image"
	"math"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func progressClockEngine() (*Engine, time.Time) {
	r := displacementMapRecipe()
	r.Navigation.StuckThresholdDist = 2
	r.Stages[0].Navigate.StuckThreshold = 2
	r.Escalation = &recipe.Escalation{ProgressTimeoutMS: 120000, StageTimeoutMS: 600000, NoChangeRepeats: 3}
	e := &Engine{Recipe: r, Runner: &actuator.Runner{FrameSize: image.Pt(1600, 900)}}
	e.nav, _ = newNavLoop(r)
	e.nav.startLeg(r.Stages[0].ID, r.Stages[0].Navigate)
	e.resetEscalation()
	start := time.Unix(100, 0)
	e.beginEscalationStage(start)
	return e, start
}

func setProgressFix(e *Engine, at time.Time, distance float64) {
	e.nav.observed, e.nav.observedAt = true, at
	e.nav.view = nav.View{PositionKnown: true, Position: recipe.Point{X: distance}, DistanceKnown: true, Distance: distance,
		Status: nav.Status{TargetID: "destination", Units: "map_px"}}
}

func TestGoalProgressUsesHistoricalBestNotOscillationOrFirstFix(t *testing.T) {
	e, start := progressClockEngine()
	for _, sample := range []struct {
		seconds  int
		distance float64
		renewed  bool
	}{
		{10, 100, false}, {20, 99.8, false}, {30, 100, false}, {40, 99.7, false},
		{60, 98, true}, {90, 105, false}, {100, 98, false}, {130, 97.5, false}, {150, 96, true},
	} {
		at := start.Add(time.Duration(sample.seconds) * time.Second)
		setProgressFix(e, at, sample.distance)
		before := e.esc.progress.at
		got, err := e.observeGoalProgress(context.Background(), at)
		if err != nil || got != sample.renewed {
			t.Fatalf("sample=%+v renewed=%t err=%v", sample, got, err)
		}
		if sample.renewed && !e.esc.progress.at.Equal(at) || !sample.renewed && !e.esc.progress.at.Equal(before) {
			t.Fatalf("sample=%+v changed clock incorrectly: %s -> %s", sample, before, e.esc.progress.at)
		}
	}
	if !e.esc.stageStart.Equal(start) {
		t.Fatal("progress renewed the absolute stage clock")
	}
}

func TestGoalProgressRejectsUntrustedAndNonDistanceChanges(t *testing.T) {
	for _, mode := range []string{"cached", "noisy", "unknown_position", "unknown_distance", "nan", "infinity", "negative", "old", "future", "zero_time", "before_stage", "heading_only", "empty_target", "inactive"} {
		t.Run(mode, func(t *testing.T) {
			e, start := progressClockEngine()
			at := start.Add(time.Second)
			setProgressFix(e, at, 100)
			if _, err := e.observeGoalProgress(context.Background(), at); err != nil {
				t.Fatal(err)
			}
			now := start.Add(50 * time.Second)
			setProgressFix(e, now, 80)
			switch mode {
			case "cached":
				e.nav.observed = false
			case "noisy":
				e.nav.view.Noisy = true
			case "unknown_position":
				e.nav.view.PositionKnown = false
			case "unknown_distance":
				e.nav.view.DistanceKnown = false
			case "nan":
				e.nav.view.Distance = math.NaN()
			case "infinity":
				e.nav.view.Distance = math.Inf(1)
			case "negative":
				e.nav.view.Distance = -1
			case "old":
				e.nav.observedAt = at
			case "future":
				e.nav.observedAt = now.Add(time.Second)
			case "zero_time":
				e.nav.observedAt = time.Time{}
			case "before_stage":
				e.nav.observedAt = start.Add(-time.Second)
			case "heading_only":
				e.nav.view.Distance, e.nav.view.Heading, e.nav.view.HeadingKnown = 100, 90, true
			case "empty_target":
				e.nav.view.Status.TargetID = ""
			case "inactive":
				e.nav.leg = "another_leg"
			}
			got, err := e.observeGoalProgress(context.Background(), now)
			if got || err != nil || !e.esc.progress.at.Equal(start) {
				t.Fatalf("renewed=%t err=%v clock=%s", got, err, e.esc.progress.at)
			}
		})
	}
}

func TestGoalProgressKeepsOldTargetSizeAndUnitsBaselines(t *testing.T) {
	for _, change := range []string{"target", "size", "units"} {
		t.Run(change, func(t *testing.T) {
			e, start := progressClockEngine()
			for i, distance := range []float64{100, 10, 100, 99.5} {
				at := start.Add(time.Duration(i+1) * time.Second)
				setProgressFix(e, at, distance)
				e.Runner.FrameSize = image.Pt(1600, 900)
				if i == 1 {
					switch change {
					case "target":
						e.nav.view.Status.TargetID = "other"
					case "size":
						e.Runner.FrameSize = image.Pt(1200, 675)
					case "units":
						e.nav.view.Status.Units = "world"
					}
				}
				if got, err := e.observeGoalProgress(context.Background(), at); got || err != nil || !e.esc.progress.at.Equal(start) {
					t.Fatalf("i=%d renewed=%t err=%v clock=%s", i, got, err, e.esc.progress.at)
				}
			}
		})
	}
}

func TestGoalProgressLateEvidenceCannotReviveOldDeadline(t *testing.T) {
	e, start := progressClockEngine()
	setProgressFix(e, start.Add(time.Second), 100)
	e.observeGoalProgress(context.Background(), start.Add(time.Second))
	setProgressFix(e, start.Add(119*time.Second), 80)
	// Capture predates the bound, but recognition returns at/after the bound.
	for _, delay := range []time.Duration{120 * time.Second, 121 * time.Second} {
		got, err := e.observeGoalProgress(context.Background(), start.Add(delay))
		if got || !errors.Is(err, ErrProgressDeadline) || !e.esc.progress.at.Equal(start) {
			t.Fatalf("renewed=%t err=%v clock=%s", got, err, e.esc.progress.at)
		}
	}
}

func TestProgressClockRenewsOnlyAtStageOrRepeatBoundary(t *testing.T) {
	e, _ := progressClockEngine()
	e.Realtime = true
	e.esc.stageKey = ""
	ctx, cancel := e.stageContext(context.Background())
	defer cancel()
	first := e.esc.progress.at
	e.esc.progress.best = map[goalProgressKey]float64{{target: "old"}: 1}
	again, stop := e.stageContext(context.Background())
	defer stop()
	a, _ := ctx.Deadline()
	b, _ := again.Deadline()
	if !a.Equal(b) || !e.esc.progress.at.Equal(first) || len(e.esc.progress.best) != 1 {
		t.Fatal("ordinary tick restarted progress clock")
	}
	for _, repeat := range []bool{false, true} {
		e.esc.progress.at = time.Now().Add(-time.Hour)
		e.esc.stageStart = e.esc.progress.at
		if repeat {
			e.esc.stageKey = ""
		} else {
			e.stageIndex++
		}
		next, stopNext := e.stageContext(context.Background())
		stopNext()
		if time.Since(e.esc.progress.at) > time.Second || len(e.esc.progress.best) != 0 || next.Err() == nil {
			t.Fatalf("new stage/repeat retained old progress baseline: at=%s best=%v err=%v", e.esc.progress.at, e.esc.progress.best, next.Err())
		}
	}
}

func TestProgressRenewalRejectsExpiredOldWallBoundWithoutTimerCallback(t *testing.T) {
	e, _ := progressClockEngine()
	e.Realtime = true
	e.esc.stageKey = ""
	initial, cancel := e.stageContext(context.Background())
	defer cancel()
	cause := e.progressDeadlineCause()
	// Model scheduling delay after observing new progress, with a context
	// whose timer has not fired. The proposed timestamp must not hide expiry.
	e.esc.progress.at = time.Now()
	next, stop, err := e.renewedProgressContext(context.Background(), initial, time.Now().Add(-time.Millisecond), cause)
	if !errors.Is(err, ErrProgressDeadline) || next != nil || stop != nil {
		t.Fatalf("revived expired old bound: next=%v err=%v", next, err)
	}
}
