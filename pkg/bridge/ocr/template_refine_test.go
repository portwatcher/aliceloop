package ocr

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math/rand"
	"testing"
)

func refinementFixture(shift image.Point) (*image.RGBA, *image.RGBA, *image.RGBA, image.Rectangle, image.Rectangle) {
	scene := image.NewRGBA(image.Rect(0, 0, 80, 60))
	draw.Draw(scene, scene.Bounds(), image.NewUniform(color.RGBA{20, 20, 20, 255}), image.Point{}, draw.Src)
	target, player := image.NewRGBA(image.Rect(0, 0, 20, 20)), image.NewRGBA(image.Rect(0, 0, 20, 20))
	rng := rand.New(rand.NewSource(431))
	for y := 0; y < 20; y++ {
		for x := 0; x < 20; x++ {
			target.SetRGBA(x, y, color.RGBA{uint8(rng.Intn(220) + 30), uint8(rng.Intn(220) + 30), uint8(rng.Intn(220) + 30), 255})
			if x < 10 {
				player.SetRGBA(x, y, color.RGBA{0, 240, 255, 255})
			}
		}
	}
	predicted := image.Rect(30, 21, 50, 41)
	playerBox := image.Rect(25, 18, 45, 38)
	draw.Draw(scene, predicted.Add(shift), target, image.Point{}, draw.Over)
	draw.Draw(scene, playerBox, player, image.Point{}, draw.Over)
	return scene, target, player, predicted, playerBox
}

func TestVisibleTemplateRefinesOnlyWithinRegistrationUncertainty(t *testing.T) {
	for _, shift := range []image.Point{{0, -1}, {1, 0}, {-1, 1}, {0, 0}} {
		scene, target, player, predicted, pb := refinementFixture(shift)
		got, found, err := RefineVisibleTemplate(context.Background(), scene, target, predicted, scene.Bounds(), player, pb, 0, 1, .99)
		if err != nil || !found || got.Box != predicted.Add(shift) || got.Score != 1 || got.CommonScore != 1 || got.Common < 8 || got.Common >= got.Visible {
			t.Fatalf("shift=%v got=%+v found=%v err=%v", shift, got, found, err)
		}
	}
	scene, target, player, predicted, pb := refinementFixture(image.Pt(0, -2))
	if got, found, err := RefineVisibleTemplate(context.Background(), scene, target, predicted, scene.Bounds(), player, pb, 0, 1, .99); err != nil || found {
		t.Fatalf("searched beyond registration uncertainty: %+v %v %v", got, found, err)
	}
}

func TestVisibleTemplateRefinementRejectsRemovedTargetAndInsufficientCommonSupport(t *testing.T) {
	for _, mode := range []string{"removed", "replaced", "covered"} {
		scene, target, player, predicted, pb := refinementFixture(image.Point{})
		if mode == "covered" {
			for y := 0; y < 20; y++ {
				for x := 0; x < 19; x++ {
					player.SetRGBA(x, y, color.RGBA{0, 240, 255, 255})
				}
			}
			pb = predicted
		} else {
			value := color.RGBA{20, 20, 20, 255}
			if mode == "replaced" {
				value = color.RGBA{255, 0, 0, 255}
			}
			draw.Draw(scene, predicted, image.NewUniform(value), image.Point{}, draw.Src)
		}
		draw.Draw(scene, pb, player, image.Point{}, draw.Over)
		if got, found, err := RefineVisibleTemplate(context.Background(), scene, target, predicted, scene.Bounds(), player, pb, 0, 1, .93); err != nil || found {
			t.Fatalf("%s fabricated a target: %+v %v %v", mode, got, found, err)
		}
	}
}

func TestVisibleTemplateRefinementCancellationAndBounds(t *testing.T) {
	scene, target, player, predicted, pb := refinementFixture(image.Point{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := RefineVisibleTemplate(ctx, scene, target, predicted, scene.Bounds(), player, pb, 0, 1, .93); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, _, err := RefineVisibleTemplate(context.Background(), scene, target, predicted, scene.Bounds(), player, pb, 0, 3, .93); err == nil {
		t.Fatal("unbounded refinement accepted")
	}
}

func TestVisibleTemplateRefinementRejectsDistinctNearbyTargets(t *testing.T) {
	scene := image.NewRGBA(image.Rect(0, 0, 80, 60))
	target, player := image.NewRGBA(image.Rect(0, 0, 1, 20)), image.NewRGBA(image.Rect(0, 0, 5, 20))
	for y := 0; y < 20; y++ {
		target.SetRGBA(0, y, color.RGBA{uint8(50 + y*9), uint8(200 - y*8), 100, 255})
		if y < 5 {
			for x := 0; x < 5; x++ {
				player.SetRGBA(x, y, color.RGBA{0, 240, 255, 255})
			}
		}
	}
	predicted, pb := image.Rect(30, 21, 31, 41), image.Rect(28, 18, 33, 38)
	for _, x := range []int{-1, 1} {
		draw.Draw(scene, predicted.Add(image.Pt(x, 0)), target, image.Point{}, draw.Over)
	}
	draw.Draw(scene, pb, player, image.Point{}, draw.Over)
	if got, found, err := RefineVisibleTemplate(context.Background(), scene, target, predicted, scene.Bounds(), player, pb, 0, 1, .999); err == nil || found {
		t.Fatalf("distinct nearby targets selected arbitrarily: %+v %v %v", got, found, err)
	}
}
