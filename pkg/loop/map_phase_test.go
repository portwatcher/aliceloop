package loop

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math/rand"
	"strings"
	"testing"
	"time"
)

func phaseWorld() (occlusionWorld, *image.RGBA) {
	w := newOcclusionWorld()
	tile := image.NewRGBA(image.Rect(0, 0, 25, 25))
	rng := rand.New(rand.NewSource(908))
	for y := 0; y < 25; y++ {
		for x := 0; x < 25; x++ {
			tile.SetRGBA(x, y, color.RGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255})
		}
	}
	for y := 3; y < 21; y++ {
		for x := 3; x < 21; x++ {
			var r, g, b int
			for dy := 0; dy < 2; dy++ {
				for dx := 0; dx < 2; dx++ {
					c := tile.RGBAAt(x+dx, y+dy)
					r, g, b = r+int(c.R), g+int(c.G), b+int(c.B)
				}
			}
			w.target.SetRGBA(x, y, color.RGBA{uint8(r / 4), uint8(g / 4), uint8(b / 4), 255})
		}
	}
	draw.Draw(w.base, w.box, w.target, image.Point{}, draw.Over)
	return w, tile
}

func TestMapTargetPhaseUsesFullSupportWithoutInventingOcclusion(t *testing.T) {
	w, tile := phaseWorld()
	direct := w.frame(image.Point{}, image.Pt(250, 240), true)
	if problem, err := w.e.trackMapTarget(context.Background(), &direct, w.goal, w.at); err != nil || problem != "" {
		t.Fatalf("anchor: %s %v", problem, err)
	}
	anchor := w.e.nav.mapAnchor
	current := w.frame(image.Point{}, image.Pt(250, 240), false)
	draw.Draw(current.Image.(draw.Image), tile.Bounds().Add(w.box.Min), tile, image.Point{}, draw.Src)
	problem, err := w.e.trackMapTarget(context.Background(), &current, w.goal, w.at.Add(time.Second))
	if err != nil || problem != "" || len(current.Blocks["target"]) != 1 {
		t.Fatalf("full-support phase rejected: %s %v", problem, err)
	}
	reading := current.Readings["target"]
	if !strings.HasPrefix(reading, "tracked ") || !strings.Contains(reading, "verification full_support_phase") || !strings.Contains(reading, "phase 0.50,0.50") || !strings.Contains(reading, "occluded_min 0.0000") {
		t.Fatalf("phase evidence hidden: %s", reading)
	}
	if w.e.nav.mapAnchor != anchor || anchor.image != direct.Image || anchor.tracked != 1 {
		t.Fatal("phase verification replaced anchor or escaped fix counting")
	}
}

func TestMapTargetPhaseKeepsLifetimeLimitsAndRejectsChangedPixels(t *testing.T) {
	for _, mode := range []string{"removed", "replaced", "expired", "fix_cap", "slow_capture", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			w, tile := phaseWorld()
			direct := w.frame(image.Point{}, image.Pt(250, 240), true)
			if problem, err := w.e.trackMapTarget(context.Background(), &direct, w.goal, w.at); err != nil || problem != "" {
				t.Fatalf("anchor: %s %v", problem, err)
			}
			anchor := w.e.nav.mapAnchor
			current := w.frame(image.Point{}, image.Pt(250, 240), false)
			draw.Draw(current.Image.(draw.Image), tile.Bounds().Add(w.box.Min), tile, image.Point{}, draw.Src)
			when := w.at.Add(time.Second)
			ctx := context.Background()
			switch mode {
			case "removed", "replaced":
				fill := color.RGBA{0, 0, 0, 255}
				if mode == "replaced" {
					fill = color.RGBA{255, 0, 0, 255}
				}
				draw.Draw(current.Image.(draw.Image), w.box.Inset(-2), image.NewUniform(fill), image.Point{}, draw.Src)
			case "expired":
				when = w.at.Add(31 * time.Second)
			case "fix_cap":
				anchor.tracked = 2
			case "slow_capture":
				current.capturedAt = time.Now().Add(-31 * time.Second)
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			before := anchor.tracked
			problem, err := w.e.trackMapTarget(ctx, &current, w.goal, when)
			if mode == "cancelled" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel ignored: %v", err)
				}
			} else if err != nil || problem == "" {
				t.Fatalf("unsafe phase tracking: %s %v", problem, err)
			}
			if len(current.Blocks["target"]) != 0 || w.e.nav.mapAnchor != anchor || anchor.tracked != before {
				t.Fatal("invalid phase published a target or changed the anchor")
			}
		})
	}
}

func TestMapTargetVisiblePhasePublishesItsFractionalEvidence(t *testing.T) {
	w, tile := phaseWorld()
	direct := w.frame(image.Point{}, image.Pt(250, 240), true)
	if problem, err := w.e.trackMapTarget(context.Background(), &direct, w.goal, w.at); err != nil || problem != "" {
		t.Fatalf("anchor: %s %v", problem, err)
	}
	anchor := w.e.nav.mapAnchor
	playerAt := w.box.Min.Add(image.Pt(-24, 0))
	current := w.frame(image.Point{}, playerAt, false)
	im := current.Image.(draw.Image)
	draw.Draw(im, tile.Bounds().Add(w.box.Min), tile, image.Point{}, draw.Src)
	draw.Draw(im, w.player.Bounds().Add(playerAt), w.player, image.Point{}, draw.Over)
	problem, err := w.e.trackMapTarget(context.Background(), &current, w.goal, w.at.Add(time.Second))
	if err != nil || problem != "" || len(current.Blocks["target"]) != 1 {
		t.Fatalf("visible phase rejected: %s %v", problem, err)
	}
	if reading := current.Readings["target"]; !strings.Contains(reading, "verification occluded_phase phase 0.50,0.50") {
		t.Fatalf("fractional visible evidence hidden: %s", reading)
	}
	if w.e.nav.mapAnchor != anchor || anchor.image != direct.Image || anchor.tracked != 1 {
		t.Fatal("visible phase replaced the direct anchor or skipped its fix limit")
	}
}
