package ocr

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"
	"math/rand"
	"strings"
	"testing"
)

func phaseFixture(size int) (*image.RGBA, *image.RGBA, image.Rectangle) {
	scene := image.NewRGBA(image.Rect(0, 0, 3*size, 3*size))
	rng := rand.New(rand.NewSource(997))
	for y := 0; y < 3*size; y++ {
		for x := 0; x < 3*size; x++ {
			scene.SetRGBA(x, y, color.RGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255})
		}
	}
	target := image.NewRGBA(image.Rect(0, 0, size, size))
	box := target.Bounds().Add(image.Pt(size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b int
			for dy := 0; dy < 2; dy++ {
				for dx := 0; dx < 2; dx++ {
					c := scene.RGBAAt(size+x+dx, size+y+dy)
					r, g, b = r+int(c.R), g+int(c.G), b+int(c.B)
				}
			}
			target.SetRGBA(x, y, color.RGBA{uint8(r / 4), uint8(g / 4), uint8(b / 4), 255})
		}
	}
	return scene, target, box
}

func TestRegisteredTemplatePhaseUsesEverySampleAtThreeSizes(t *testing.T) {
	for _, size := range []int{16, 24, 40} {
		scene, target, predicted := phaseFixture(size)
		integer, _, err := MatchTemplateContext(context.Background(), scene, target, scene.Bounds())
		if err != nil || integer >= .93 {
			t.Fatalf("fixture must expose integer sampling failure: %v %v", integer, err)
		}
		got, found, err := RefineRegisteredTemplatePhase(context.Background(), scene, target, predicted, scene.Bounds(), 1, .99)
		if err != nil || !found || got.Box != predicted || got.PhaseX != .5 || got.PhaseY != .5 || got.Support != size*size || got.Score < .99 {
			t.Fatalf("size=%d got=%+v found=%v err=%v", size, got, found, err)
		}
	}
}

func TestRegisteredTemplatePhaseRejectsMissingReplacedAndOutsideUncertainty(t *testing.T) {
	for _, mode := range []string{"removed", "replaced", "outside"} {
		scene, target, predicted := phaseFixture(24)
		switch mode {
		case "removed":
			draw.Draw(scene, scene.Bounds(), image.NewUniform(color.Black), image.Point{}, draw.Src)
		case "replaced":
			draw.Draw(scene, predicted.Inset(-2), image.NewUniform(color.RGBA{255, 0, 0, 255}), image.Point{}, draw.Src)
		case "outside":
			predicted = predicted.Add(image.Pt(3, 0))
		}
		got, found, err := RefineRegisteredTemplatePhase(context.Background(), scene, target, predicted, scene.Bounds(), 1, .93)
		if err != nil || found {
			t.Fatalf("%s fabricated target: %+v %v %v", mode, got, found, err)
		}
	}
}

func TestRegisteredTemplatePhaseRejectsDistinctNearbyTargets(t *testing.T) {
	scene := image.NewRGBA(image.Rect(0, 0, 40, 40))
	target := image.NewRGBA(image.Rect(0, 0, 1, 12))
	for y := 0; y < 12; y++ {
		target.SetRGBA(0, y, color.RGBA{uint8(50 + y*10), uint8(200 - y*8), 100, 255})
	}
	predicted := target.Bounds().Add(image.Pt(20, 15))
	for _, dx := range []int{-1, 1} {
		draw.Draw(scene, predicted.Add(image.Pt(dx, 0)), target, image.Point{}, draw.Src)
	}
	got, found, err := RefineRegisteredTemplatePhase(context.Background(), scene, target, predicted, scene.Bounds(), 1, .999)
	if err == nil || !strings.Contains(err.Error(), "ambiguous") || found {
		t.Fatalf("ambiguous targets selected: %+v %v %v", got, found, err)
	}
}

func TestRegisteredTemplatePhasePreservesNonzeroOriginsAndRejectsEmptyAlpha(t *testing.T) {
	scene, target, predicted := phaseFixture(24)
	shift := image.Pt(100, 200)
	shiftedScene := image.NewRGBA(scene.Bounds().Add(shift))
	draw.Draw(shiftedScene, shiftedScene.Bounds(), scene, scene.Bounds().Min, draw.Src)
	shiftedTarget := image.NewRGBA(target.Bounds().Add(image.Pt(7, 9)))
	draw.Draw(shiftedTarget, shiftedTarget.Bounds(), target, target.Bounds().Min, draw.Src)
	got, found, err := RefineRegisteredTemplatePhase(context.Background(), shiftedScene, shiftedTarget, predicted.Add(shift), shiftedScene.Bounds(), 1, .99)
	if err != nil || !found || got.Box != predicted.Add(shift) || got.PhaseX != .5 || got.PhaseY != .5 || got.Support != 24*24 {
		t.Fatalf("nonzero origins changed matching: %+v %v %v", got, found, err)
	}
	empty := image.NewRGBA(target.Bounds())
	if _, _, err := RefineRegisteredTemplatePhase(context.Background(), scene, empty, predicted, scene.Bounds(), 1, .93); err == nil {
		t.Fatal("empty alpha support accepted")
	}
}

func TestRegisteredTemplatePhaseRejectsInvalidBoundsAndCancellation(t *testing.T) {
	scene, target, predicted := phaseFixture(24)
	for _, threshold := range []float64{0, -1, 1.1, math.NaN(), math.Inf(1)} {
		if _, _, err := RefineRegisteredTemplatePhase(context.Background(), scene, target, predicted, scene.Bounds(), 1, threshold); err == nil {
			t.Fatalf("invalid threshold %f accepted", threshold)
		}
	}
	for _, radius := range []int{0, 3} {
		if _, _, err := RefineRegisteredTemplatePhase(context.Background(), scene, target, predicted, scene.Bounds(), radius, .93); err == nil {
			t.Fatalf("invalid radius %d accepted", radius)
		}
	}
	if _, found, err := RefineRegisteredTemplatePhase(context.Background(), scene, target, predicted, predicted, 1, .99); err != nil || found {
		t.Fatalf("fractional sample escaped ROI: found=%v err=%v", found, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := RefineRegisteredTemplatePhase(ctx, scene, target, predicted, scene.Bounds(), 1, .93); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	canceling := &cancelPhaseImage{Image: target, cancel: cancel}
	if _, _, err := RefineRegisteredTemplatePhase(ctx, scene, canceling, predicted, scene.Bounds(), 1, .93); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation during support preparation ignored: %v", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	canceling = &cancelPhaseImage{Image: scene, cancel: cancel}
	if _, _, err := RefineRegisteredTemplatePhase(ctx, canceling, target, predicted, scene.Bounds(), 1, .93); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation during scoring ignored: %v", err)
	}
}

type cancelPhaseImage struct {
	image.Image
	cancel context.CancelFunc
}

func (i *cancelPhaseImage) At(x, y int) color.Color {
	i.cancel()
	return i.Image.At(x, y)
}
