package ocr

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"
	"testing"
)

func TestHalfPixelFindsFullSupportWithoutIntegerCandidate(t *testing.T) {
	for _, size := range []int{16, 24, 40} {
		scene, target, box := phaseFixture(size)
		integer, err := MatchTemplatesContext(context.Background(), scene, target, scene.Bounds(), .99, 2)
		if err != nil || len(integer) != 0 {
			t.Fatalf("fixture must have no integer candidate: %+v %v", integer, err)
		}
		got, err := MatchTemplatesHalfPixelContext(context.Background(), scene, target, scene.Bounds(), .99, 1)
		if err != nil || len(got) != 1 {
			t.Fatalf("size=%d: %+v %v", size, got, err)
		}
		m := got[0]
		if m.Box != box || m.PhaseX != .5 || m.PhaseY != .5 || m.Support != size*size || m.Score < .99 {
			t.Fatalf("lost full support/phase: %+v", m)
		}
	}
}

func TestHalfPixelChecksLaterPhaseForSecondObject(t *testing.T) {
	phaseScene, target, phaseBox := phaseFixture(24)
	scene := image.NewRGBA(image.Rect(0, 0, 150, 80))
	draw.Draw(scene, phaseScene.Bounds(), phaseScene, phaseScene.Bounds().Min, draw.Src)
	integerBox := target.Bounds().Add(image.Pt(110, 20))
	draw.Draw(scene, integerBox, target, target.Bounds().Min, draw.Src)
	integer, err := MatchTemplatesContext(context.Background(), scene, target, scene.Bounds(), .99, 1)
	if err != nil || len(integer) != 1 || integer[0].Box != integerBox {
		t.Fatalf("fixture integer candidate: %+v %v", integer, err)
	}
	got, err := MatchTemplatesHalfPixelContext(context.Background(), scene, target, scene.Bounds(), .99, 1)
	if err == nil || len(got) != 0 || !strings.Contains(err.Error(), "max_matches") {
		t.Fatalf("returned integer target before checking half-phase second object: %+v %v", got, err)
	}
	got, err = MatchTemplatesHalfPixelContext(context.Background(), scene, target, scene.Bounds(), .99, 2)
	if err != nil || len(got) != 2 || got[0].Box != integerBox || got[0].Score != 1 || got[1].Box != phaseBox || got[1].PhaseX != .5 || got[1].PhaseY != .5 {
		t.Fatalf("complete candidate set missing: %+v %v", got, err)
	}
}

func TestHalfPixelDeduplicatesOneObjectAcrossPhases(t *testing.T) {
	target := repeatedIcon()
	scene := image.NewRGBA(image.Rect(0, 0, 60, 60))
	box := target.Bounds().Add(image.Pt(25, 25))
	draw.Draw(scene, box, target, target.Bounds().Min, draw.Src)
	got, err := MatchTemplatesHalfPixelContext(context.Background(), scene, target, scene.Bounds(), .9, 1)
	if err != nil || len(got) != 1 || got[0].Box != box || got[0].Score != 1 || got[0].PhaseX != 0 || got[0].PhaseY != 0 {
		t.Fatalf("one object became ambiguous: %+v %v", got, err)
	}
	// Explicit overlapping candidates verify that NMS sees all raw phases,
	// rather than finalizing a different candidate set within each phase.
	ms := []TemplatePhaseMatch{{Box: box, Score: .98, PhaseX: .5}, {Box: box.Add(image.Pt(1, 0)), Score: .99, PhaseY: .5}, {Box: box.Add(image.Pt(25, 0)), Score: .97}}
	got, err = suppressHalfPixelMatches(context.Background(), ms, 2)
	if err != nil || len(got) != 2 || got[0].Score != .99 || got[0].PhaseY != .5 {
		t.Fatalf("cross-phase NMS lost best metadata: %+v %v", got, err)
	}
}

func TestHalfPixelNonzeroBoundsAndROIFootprint(t *testing.T) {
	scene, target, box := phaseFixture(24)
	shift := image.Pt(100, 200)
	shifted := image.NewRGBA(scene.Bounds().Add(shift))
	draw.Draw(shifted, shifted.Bounds(), scene, scene.Bounds().Min, draw.Src)
	shiftedTarget := image.NewRGBA(target.Bounds().Add(image.Pt(7, 9)))
	draw.Draw(shiftedTarget, shiftedTarget.Bounds(), target, target.Bounds().Min, draw.Src)
	box = box.Add(shift)
	got, err := MatchTemplatesHalfPixelContext(context.Background(), shifted, shiftedTarget, box.Inset(-1), .99, 1)
	if err != nil || len(got) != 1 || got[0].Box != box || got[0].Support != 24*24 {
		t.Fatalf("nonzero bounds: %+v %v", got, err)
	}
	// The real target's fractional footprint extends beyond this ROI. The
	// canvas fits, but no sample outside the ROI may complete it.
	got, err = MatchTemplatesHalfPixelContext(context.Background(), shifted, shiftedTarget, box, .99, 1)
	if err != nil || len(got) != 0 {
		t.Fatalf("sampled outside ROI: %+v %v", got, err)
	}
	// A fully integer-aligned target fitting exactly must not be rejected
	// just because the other three phases have no legal positions.
	exact := image.NewRGBA(box)
	draw.Draw(exact, box, target, target.Bounds().Min, draw.Src)
	got, err = MatchTemplatesHalfPixelContext(context.Background(), exact, shiftedTarget, box, 1, 1)
	if err != nil || len(got) != 1 || got[0].Box != box || got[0].PhaseX != 0 || got[0].PhaseY != 0 {
		t.Fatalf("valid integer boundary rejected: %+v %v", got, err)
	}
}

func TestHalfPixelSparseAlphaKeepsCanvasAndCompleteSupport(t *testing.T) {
	scene, target, box := phaseFixture(24)
	count := 0
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			if (x+y)%3 != 0 {
				target.SetRGBA(x, y, color.RGBA{})
			} else {
				count++
			}
		}
	}
	got, err := MatchTemplatesHalfPixelContext(context.Background(), scene, target, scene.Bounds(), .99, 1)
	if err != nil || len(got) != 1 || got[0].Box != box || got[0].Support != count {
		t.Fatalf("masked support/canvas changed: %+v %v", got, err)
	}
	// Even transparent template edges belong to its canvas; no crop can
	// authorize a target that does not fit the requested ROI.
	if _, err := MatchTemplatesHalfPixelContext(context.Background(), scene, target, box.Inset(1), .99, 1); err == nil {
		t.Fatal("cropped transparent template edges")
	}
}

func TestHalfPixelRejectsDenseEmptyInvalidAndAbsent(t *testing.T) {
	scene, target, _ := phaseFixture(24)
	for _, threshold := range []float64{0, -1, 1.1, math.NaN(), math.Inf(1)} {
		if got, err := MatchTemplatesHalfPixelContext(context.Background(), scene, target, scene.Bounds(), threshold, 1); err == nil || len(got) != 0 {
			t.Fatalf("threshold %v: %+v %v", threshold, got, err)
		}
	}
	for _, limit := range []int{0, 65} {
		if _, err := MatchTemplatesHalfPixelContext(context.Background(), scene, target, scene.Bounds(), .93, limit); err == nil {
			t.Fatalf("limit %d accepted", limit)
		}
	}
	for _, im := range []image.Image{nil, image.NewRGBA(image.Rectangle{}), image.NewRGBA(target.Bounds())} {
		if got, err := MatchTemplatesHalfPixelContext(context.Background(), scene, im, scene.Bounds(), .93, 1); err == nil || len(got) != 0 {
			t.Fatalf("invalid/empty alpha accepted: %+v %v", got, err)
		}
	}
	if _, err := MatchTemplatesHalfPixelContext(context.Background(), nil, target, scene.Bounds(), .93, 1); err == nil {
		t.Fatal("nil scene accepted")
	}
	draw.Draw(scene, scene.Bounds(), image.NewUniform(color.Black), image.Point{}, draw.Src)
	if got, err := MatchTemplatesHalfPixelContext(context.Background(), scene, target, scene.Bounds(), .99, 2); err != nil || len(got) != 0 {
		t.Fatalf("absent target: %+v %v", got, err)
	}
	dense := image.NewRGBA(image.Rect(0, 0, 320, 320))
	draw.Draw(dense, dense.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	white := image.NewRGBA(image.Rect(0, 0, 1, 1))
	white.SetRGBA(0, 0, color.RGBA{255, 255, 255, 255})
	if got, err := MatchTemplatesHalfPixelContext(context.Background(), dense, white, dense.Bounds(), 1, 64); err == nil || !strings.Contains(err.Error(), "dense") || len(got) != 0 {
		t.Fatalf("dense candidates were truncated: %d %v", len(got), err)
	}
	tooLarge := &halfPixelBoundsOnly{bounds: image.Rect(0, 0, halfPixelMaxScenePixels+1, 1)}
	if _, err := MatchTemplatesHalfPixelContext(context.Background(), tooLarge, white, tooLarge.Bounds(), .99, 1); err == nil {
		t.Fatal("oversized scene accepted")
	}
	tooLarge.bounds = image.Rect(0, 0, halfPixelMaxTemplatePixels+1, 1)
	if _, err := MatchTemplatesHalfPixelContext(context.Background(), tooLarge, tooLarge, tooLarge.Bounds(), .99, 1); err == nil {
		t.Fatal("oversized template accepted")
	}
}

type halfPixelBoundsOnly struct{ bounds image.Rectangle }

func (i *halfPixelBoundsOnly) Bounds() image.Rectangle { return i.bounds }
func (i *halfPixelBoundsOnly) ColorModel() color.Model { return color.RGBA64Model }
func (i *halfPixelBoundsOnly) At(x, y int) color.Color {
	panic("invalid allocation bounds reached pixel reading")
}

func TestHalfPixelCancellationReturnsNoPartialCandidates(t *testing.T) {
	scene, target, _ := phaseFixture(24)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := MatchTemplatesHalfPixelContext(ctx, scene, target, scene.Bounds(), .99, 1); !errors.Is(err, context.Canceled) || len(got) != 0 {
		t.Fatalf("pre-cancel: %+v %v", got, err)
	}
	for _, which := range []string{"template", "scene"} {
		ctx, cancel := context.WithCancel(context.Background())
		var img, tpl image.Image = scene, target
		if which == "template" {
			tpl = &cancelPhaseImage{Image: target, cancel: cancel}
		} else {
			img = &cancelPhaseImage{Image: scene, cancel: cancel}
		}
		got, err := MatchTemplatesHalfPixelContext(ctx, img, tpl, scene.Bounds(), .99, 1)
		if !errors.Is(err, context.Canceled) || len(got) != 0 {
			t.Fatalf("cancel in %s preparation: %+v %v", which, got, err)
		}
		cancel()
	}
	plane := halfPixelPlane{w: 100, h: 100, px: make([]uint32, 30000)}
	if _, err := halfPixelSamplePlane(ctx, plane, 1, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("phase preparation cancel: %v", err)
	}
	tmpl, err := prepareHalfPixelTemplate(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	partial := []TemplatePhaseMatch{{Score: 1, Box: target.Bounds()}}
	if got, err := searchHalfPixelPhase(ctx, plane, tmpl, image.Point{}, 0, 0, .99, partial); !errors.Is(err, context.Canceled) || len(got) != 0 {
		t.Fatalf("scanner cancellation retained partial result: %+v %v", got, err)
	}
	if got, err := suppressHalfPixelMatches(ctx, partial, 1); !errors.Is(err, context.Canceled) || len(got) != 0 {
		t.Fatalf("NMS cancellation retained result: %+v %v", got, err)
	}
	if _, err := halfPixelSamplePlane(&halfPixelBudgetContext{Context: context.Background(), remaining: 10}, plane, 1, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation during phase construction: %v", err)
	}
	if got, err := searchHalfPixelPhase(&halfPixelBudgetContext{Context: context.Background(), remaining: 3}, plane, tmpl, image.Point{}, 0, 0, .99, partial); !errors.Is(err, context.Canceled) || len(got) != 0 {
		t.Fatalf("cancellation during scanning retained result: %+v %v", got, err)
	}
	partial = append(partial, TemplatePhaseMatch{Score: .99, Box: target.Bounds().Add(image.Pt(100, 100))})
	if got, err := suppressHalfPixelMatches(&halfPixelBudgetContext{Context: context.Background(), remaining: 3}, partial, 2); !errors.Is(err, context.Canceled) || len(got) != 0 {
		t.Fatalf("cancellation after first NMS result retained result: %+v %v", got, err)
	}
}

type halfPixelBudgetContext struct {
	context.Context
	remaining int
}

func (c *halfPixelBudgetContext) Err() error {
	c.remaining--
	if c.remaining <= 0 {
		return context.Canceled
	}
	return nil
}

func TestHalfPixelPartialAlphaMatchesExistingCutoff(t *testing.T) {
	target := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	target.SetNRGBA(0, 0, color.NRGBA{R: 200, G: 80, B: 30, A: 128})
	target.SetNRGBA(1, 0, color.NRGBA{R: 250, G: 20, B: 200, A: 127})
	scene := image.NewRGBA64(target.Bounds())
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			scene.Set(x, y, target.At(x, y))
		}
	}
	legacy, err := MatchTemplatesContext(context.Background(), scene, target, scene.Bounds(), 1, 1)
	if err != nil || len(legacy) != 1 {
		t.Fatalf("legacy fixture: %+v %v", legacy, err)
	}
	got, err := MatchTemplatesHalfPixelContext(context.Background(), scene, target, scene.Bounds(), 1, 1)
	if err != nil || len(got) != 1 || got[0].Support != 1 || got[0].Score != legacy[0].Score {
		t.Fatalf("alpha cutoff changed: %+v %v", got, err)
	}
}

func TestHalfPixelFractionalPrecisionCannotInflateThreshold(t *testing.T) {
	for _, hy := range []int{0, 1} {
		scene := image.NewRGBA64(image.Rect(0, 0, 2, hy+1))
		for y := 0; y <= hy; y++ {
			for x := 0; x < 2; x++ {
				scene.SetRGBA64(x, y, color.RGBA64{A: 65535})
			}
		}
		scene.SetRGBA64(1, hy, color.RGBA64{R: 1, G: 1, B: 1, A: 65535})
		target := image.NewRGBA64(image.Rect(0, 0, 1, 1))
		target.SetRGBA64(0, 0, color.RGBA64{A: 65535})
		ctx := context.Background()
		src, err := prepareHalfPixelScene(ctx, scene, scene.Bounds())
		if err != nil {
			t.Fatal(err)
		}
		phase, err := halfPixelSamplePlane(ctx, src, 1, hy)
		if err != nil {
			t.Fatal(err)
		}
		tmpl, err := prepareHalfPixelTemplate(ctx, target)
		if err != nil {
			t.Fatal(err)
		}
		fraction := 1 / float64(2*(hy+1))
		score := 1 - fraction/65535
		// Flooring RGB to 16 bits would turn this actual fractional error
		// into zero and incorrectly accept threshold=1.
		if got, err := searchHalfPixelPhase(ctx, phase, tmpl, image.Point{}, 1, hy, 1, nil); err != nil || len(got) != 0 {
			t.Fatalf("hy=%d rounding authorized a false perfect match: %+v %v", hy, got, err)
		}
		got, err := searchHalfPixelPhase(ctx, phase, tmpl, image.Point{}, 1, hy, score-1e-8, nil)
		if err != nil || len(got) != 1 || math.Abs(got[0].Score-score) > 1e-14 {
			t.Fatalf("hy=%d exact score lost: %+v %v want %.16f", hy, got, err, score)
		}
	}
}
