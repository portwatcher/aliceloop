package ocr

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"
)

func visibleQuarterFixture(dx, dy float64) (*image.RGBA, *image.RGBA, *image.RGBA, image.Rectangle, image.Rectangle) {
	scene, target, predicted := phaseFixture(24)
	// Build the reference at a known quarter-pixel phase from four source
	// samples with explicit bilinear weights; the subsequent occluder hides
	// those source pixels only after the original target has been defined.
	ix, iy := int(math.Floor(dx)), int(math.Floor(dy))
	fx, fy := dx-float64(ix), dy-float64(iy)
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			var channels [3]float64
			for sy := 0; sy < 2; sy++ {
				for sx := 0; sx < 2; sx++ {
					wx, wy := 1-fx, 1-fy
					if sx == 1 {
						wx = fx
					}
					if sy == 1 {
						wy = fy
					}
					c := scene.RGBAAt(predicted.Min.X+x+ix+sx, predicted.Min.Y+y+iy+sy)
					for k, value := range []uint8{c.R, c.G, c.B} {
						channels[k] += float64(value) * wx * wy
					}
				}
			}
			target.SetRGBA(x, y, color.RGBA{uint8(channels[0]), uint8(channels[1]), uint8(channels[2]), 255})
		}
	}
	player := image.NewRGBA(image.Rect(0, 0, 24, 24))
	for y := 2; y < 22; y++ {
		for x := 0; x < 10; x++ {
			player.SetRGBA(x, y, color.RGBA{0, 240, 255, 255})
		}
	}
	pb := player.Bounds().Add(predicted.Min.Add(image.Pt(-4, 0)))
	draw.Draw(scene, pb, player, image.Point{}, draw.Over)
	return scene, target, player, predicted, pb
}

func TestVisibleTemplateQuarterPhaseWithRealOcclusion(t *testing.T) {
	for _, offset := range [][2]float64{{.25, .5}, {-.75, -.5}} {
		scene, target, player, predicted, pb := visibleQuarterFixture(offset[0], offset[1])
		got, found, err := RefineVisibleTemplate(context.Background(), scene, target, predicted, scene.Bounds(), player, pb, 0, 1, .99)
		want := predicted.Add(image.Pt(int(math.Floor(offset[0])), int(math.Floor(offset[1]))))
		if err != nil || !found || got.Box != want || got.PhaseX != .25 || got.PhaseY != .5 || got.Score < .99 || got.CommonScore < .99 || got.Common < 8 || got.Common > got.Visible || got.Visible >= got.Total {
			t.Fatalf("offset=%v got=%+v found=%v err=%v", offset, got, found, err)
		}
	}
}

func TestVisibleTemplateQuarterPhaseRejectsRemovedReplacedAndEdge(t *testing.T) {
	for _, mode := range []string{"removed", "replaced", "roi edge", "outside window"} {
		scene, target, player, predicted, pb := visibleQuarterFixture(.25, .5)
		region := scene.Bounds()
		switch mode {
		case "removed", "replaced":
			c := color.RGBA{0, 0, 0, 255}
			if mode == "replaced" {
				c = color.RGBA{255, 0, 0, 255}
			}
			draw.Draw(scene, predicted.Inset(-2), image.NewUniform(c), image.Point{}, draw.Src)
			draw.Draw(scene, pb, player, image.Point{}, draw.Over)
		case "roi edge":
			region = predicted
		case "outside window":
			predicted = predicted.Add(image.Pt(-2, 0))
		}
		got, found, err := RefineVisibleTemplate(context.Background(), scene, target, predicted, region, player, pb, 0, 1, .99)
		if err != nil || found {
			t.Fatalf("%s accepted: %+v %v %v", mode, got, found, err)
		}
	}
}

func TestVisiblePhaseExcludesAnyCoveredInterpolationNeighbor(t *testing.T) {
	plane := rgbPlane{w: 3, h: 3, mask: make([]bool, 9)}
	box := image.Rect(10, 20, 13, 23)
	at := image.Pt(10, 20)
	for _, neighbor := range []image.Point{{1, 0}, {0, 1}, {1, 1}} {
		for i := range plane.mask {
			plane.mask[i] = false
		}
		plane.mask[neighbor.Y*3+neighbor.X] = true
		if !uncoveredPhase(at, 0, 0, plane, box) || uncoveredPhase(at, .25, .75, plane, box) {
			t.Fatalf("nonzero neighbor weight ignored at %v", neighbor)
		}
	}
}

func TestVisibleTemplateQuarterPhaseCancellationDuringScoring(t *testing.T) {
	scene, target, player, predicted, pb := visibleQuarterFixture(.25, .5)
	ctx, cancel := context.WithCancel(context.Background())
	cancelling := &cancelPhaseImage{Image: scene, cancel: cancel}
	if _, _, err := RefineVisibleTemplate(ctx, cancelling, target, predicted, scene.Bounds(), player, pb, 0, 1, .99); !errors.Is(err, context.Canceled) {
		t.Fatalf("partial score survived cancellation: %v", err)
	}
}
