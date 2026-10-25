package loop

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"
	"time"
)

func TestMapPossibleFootprintCannotConvertUncertaintyToDeepOcclusion(t *testing.T) {
	w := newOcclusionWorld()
	// A faint alpha edge is possible support but not certain matching support.
	// It cannot turn a partly visible target into the fully hidden exception.
	for y := 0; y < 36; y++ {
		for x := 18; x < 36; x++ {
			w.player.SetRGBA(x, y, color.RGBA{A: 1})
		}
	}
	direct := w.frame(image.Point{}, image.Pt(250, 240), true)
	if problem, err := w.e.trackMapTarget(context.Background(), &direct, w.goal, w.at); problem != "" || err != nil {
		t.Fatal(problem, err)
	}
	anchor := w.e.nav.mapAnchor
	current := w.frame(image.Point{}, w.box.Min.Sub(image.Pt(6, 6)), false)
	problem, err := w.e.trackMapTarget(context.Background(), &current, w.goal, w.at.Add(time.Second))
	if err != nil || !strings.Contains(problem, "insufficient verified target support") || anchor.tracked != 0 || len(current.Blocks["target"]) != 0 {
		t.Fatalf("uncertain pixels bypassed verification: %q %v %+v", problem, err, current.Blocks)
	}
}

func TestMapPossibleSupportKeepsCurrentTargetEvidenceAndFixedAnchor(t *testing.T) {
	for _, mode := range []string{"intact", "removed", "replaced", "nearby unrelated"} {
		t.Run(mode, func(t *testing.T) {
			w := newOcclusionWorld()
			direct := w.frame(image.Point{}, image.Pt(250, 240), true)
			if problem, err := w.e.trackMapTarget(context.Background(), &direct, w.goal, w.at); problem != "" || err != nil {
				t.Fatal(problem, err)
			}
			anchor := w.e.nav.mapAnchor
			playerAt := image.Pt(328, 236)
			current := w.frame(image.Point{}, playerAt, false)
			if mode != "intact" {
				im := current.Image.(draw.Image)
				fill := color.RGBA{A: 255}
				if mode == "replaced" {
					fill.R = 255
				}
				draw.Draw(im, w.box, image.NewUniform(fill), image.Point{}, draw.Src)
				if mode == "nearby unrelated" {
					draw.Draw(im, w.box.Add(image.Pt(40, 0)), w.target, image.Point{}, draw.Over)
				}
				draw.Draw(im, w.player.Bounds().Add(playerAt), w.player, image.Point{}, draw.Over)
			}
			problem, err := w.e.trackMapTarget(context.Background(), &current, w.goal, w.at.Add(time.Second))
			if mode == "intact" {
				if err != nil || problem != "" || !strings.Contains(current.Readings["target"], "visibility_support bilinear_possible") || !strings.Contains(current.Readings["target"], "registered_certain_visible") || anchor.tracked != 1 {
					t.Fatalf("support evidence missing: %q %v %q", problem, err, current.Readings["target"])
				}
			} else if err != nil || problem == "" || len(current.Blocks["target"]) != 0 || anchor.tracked != 0 {
				t.Fatalf("unverified target escaped support checks: %q %v %+v", problem, err, current.Blocks)
			}
			if w.e.nav.mapAnchor != anchor || anchor.image != direct.Image {
				t.Fatal("inferred support replaced direct anchor")
			}
		})
	}
}
