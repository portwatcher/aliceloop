package loop

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/nav"
)

func TestMapOcclusionReviewRequiresVisibleTargetToRemain(t *testing.T) {
	for _, mode := range []string{"intact", "removed", "replaced"} {
		t.Run(mode, func(t *testing.T) {
			w := newOcclusionWorld()
			direct := w.frame(image.Point{}, image.Pt(250, 240), true)
			if problem, err := w.e.trackMapTarget(context.Background(), &direct, w.goal, w.at); err != nil || problem != "" {
				t.Fatalf("anchor: %s %v", problem, err)
			}
			// The observed player's opaque pixels cover only the rightmost
			// three columns of the target's eighteen-column support. Registration
			// is still perfect if the visible remainder disappears or changes.
			playerAt := image.Pt(328, 236)
			current := w.frame(image.Point{}, playerAt, false)
			if mode != "intact" {
				im := current.Image.(*image.RGBA)
				fill := color.RGBA{0, 0, 0, 255}
				if mode == "replaced" {
					fill = color.RGBA{230, 20, 20, 255}
				}
				draw.Draw(im, w.box, image.NewUniform(fill), image.Point{}, draw.Src)
				draw.Draw(im, w.player.Bounds().Add(playerAt), w.player, image.Point{}, draw.Over)
			}
			problem, err := w.e.trackMapTarget(context.Background(), &current, w.goal, w.at.Add(time.Second))
			if mode == "intact" {
				if err != nil || problem != "" || !strings.HasPrefix(current.Readings["target"], "tracked ") {
					t.Fatalf("intact visible target refused: %s %v %q", problem, err, current.Readings["target"])
				}
			} else if err != nil || problem == "" || len(current.Blocks["target"]) != 0 || w.e.nav.mapAnchor.tracked != 0 {
				t.Fatalf("geometric overlap impersonated true target occlusion: problem=%q err=%v reading=%q tracked=%d", problem, err, current.Readings["target"], w.e.nav.mapAnchor.tracked)
			}
		})
	}
}

func TestMapOcclusionReviewCannotReuseAnchorAcrossLegsOrTargets(t *testing.T) {
	for _, mode := range []string{"stage", "target", "size"} {
		t.Run(mode, func(t *testing.T) {
			w := newOcclusionWorld()
			direct := w.frame(image.Point{}, image.Pt(250, 240), true)
			if problem, err := w.e.trackMapTarget(context.Background(), &direct, w.goal, w.at); err != nil || problem != "" {
				t.Fatalf("anchor: %s %v", problem, err)
			}
			current := w.frame(image.Point{}, image.Pt(298, 235), false)
			switch mode {
			case "stage":
				w.e.nav.tracker = nav.NewTracker(nav.TrackerConfig{}, 4)
				w.e.nav.startLeg("next", w.goal)
			case "target":
				w.e.Recipe.Perception.ROIs["other"] = w.e.Recipe.Perception.ROIs["target"]
				w.e.templates["other"] = w.target
				w.goal.POI = "other"
			case "size":
				current.Image = image.NewRGBA(image.Rect(0, 0, 800, 600))
			}
			problem, err := w.e.trackMapTarget(context.Background(), &current, w.goal, w.at.Add(time.Second))
			if err != nil || problem == "" || len(current.Blocks[w.goal.POI]) != 0 {
				t.Fatalf("old anchor survived %s: %q %v %+v", mode, problem, err, current.Blocks)
			}
		})
	}
}

func TestMapOcclusionReviewCancellationCannotPublishOrReplaceAnchor(t *testing.T) {
	for _, mode := range []string{"direct", "tracked"} {
		t.Run(mode, func(t *testing.T) {
			w := newOcclusionWorld()
			if mode == "tracked" {
				direct := w.frame(image.Point{}, image.Pt(250, 240), true)
				if problem, err := w.e.trackMapTarget(context.Background(), &direct, w.goal, w.at); err != nil || problem != "" {
					t.Fatalf("anchor: %s %v", problem, err)
				}
			}
			anchor := w.e.nav.mapAnchor
			current := w.frame(image.Point{}, image.Pt(298, 235), false)
			if mode == "direct" {
				current = w.frame(image.Point{}, image.Pt(250, 240), true)
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			_, err := w.e.trackMapTarget(ctx, &current, w.goal, w.at.Add(time.Second))
			if !errors.Is(err, context.Canceled) || w.e.nav.mapAnchor != anchor {
				t.Fatalf("cancellation changed anchor: %v", err)
			}
			if mode == "tracked" && (anchor.tracked != 0 || len(current.Blocks["target"]) != 0) {
				t.Fatalf("cancellation published an inferred target: %+v", current.Blocks)
			}
		})
	}
}

func TestMapOcclusionReviewIncludesPreRegistrationRecognitionDelay(t *testing.T) {
	w := newOcclusionWorld()
	direct := w.frame(image.Point{}, image.Pt(250, 240), true)
	if problem, err := w.e.trackMapTarget(context.Background(), &direct, w.goal, w.at); err != nil || problem != "" {
		t.Fatalf("anchor: %s %v", problem, err)
	}
	current := w.frame(image.Point{}, image.Pt(298, 235), false)
	// Recognition elapsed after capture is part of the lifetime even when
	// the registration itself starts only now and finishes quickly.
	current.capturedAt = time.Now().Add(-31 * time.Second)
	problem, err := w.e.trackMapTarget(context.Background(), &current, w.goal, w.at.Add(time.Second))
	if err != nil || !strings.Contains(problem, "expired during") || len(current.Blocks["target"]) != 0 || w.e.nav.mapAnchor.tracked != 0 {
		t.Fatalf("slow recognition extended anchor lifetime: problem=%q err=%v blocks=%+v", problem, err, current.Blocks)
	}
}
