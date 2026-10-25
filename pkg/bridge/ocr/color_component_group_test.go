package ocr

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func groupComponentSpec() recipe.ColorComponent {
	return recipe.ColorComponent{Hue: [2]float64{350, 10}, MinSaturation: .8, MinValue: .7, MinArea: .001, MaxArea: .05, ConnectRadius: .01}
}

func paintComponent(img draw.Image, box image.Rectangle) {
	draw.Draw(img, box, image.NewUniform(color.RGBA{255, 0, 0, 255}), image.Point{}, draw.Src)
}

func TestColorComponentConnectsFragmentsWithoutInventingSupport(t *testing.T) {
	for _, scale := range []int{1, 2, 4} {
		origin := image.Pt(17, 23)
		img := image.NewRGBA(image.Rect(0, 0, 200*scale, 100*scale).Add(origin))
		left := image.Rect(20*scale, 30*scale, 23*scale, 35*scale).Add(origin)
		right := image.Rect(25*scale, 30*scale, 28*scale, 35*scale).Add(origin)
		paintComponent(img, left)
		paintComponent(img, right)
		spec := groupComponentSpec()
		c, found, err := UniqueColorComponent(context.Background(), img, img.Bounds(), spec)
		if err != nil || !found || c.Box != left.Union(right) || c.Pixels != 30*scale*scale || c.Fraction != .0015 {
			t.Fatalf("scale %d lost original support or bounds: %+v found=%v err=%v", scale, c, found, err)
		}
		spec.ConnectRadius = 0
		if c, found, err := UniqueColorComponent(context.Background(), img, img.Bounds(), spec); err != nil || found {
			t.Fatalf("default connectivity changed: %+v found=%v err=%v", c, found, err)
		}
	}
}

func TestColorComponentGroupedTargetsRemainAmbiguous(t *testing.T) {
	for _, radius := range []float64{.01, .02} {
		for _, secondSize := range []int{3, 6} {
			img := image.NewRGBA(image.Rect(0, 0, 200, 100))
			for _, x := range []int{20, 25} {
				paintComponent(img, image.Rect(x, 30, x+3, 35))
				paintComponent(img, image.Rect(x+100, 30, x+100+secondSize, 35))
			}
			spec := groupComponentSpec()
			spec.ConnectRadius = radius
			c, found, err := UniqueColorComponent(context.Background(), img, img.Bounds(), spec)
			if err == nil || found || !c.Box.Empty() {
				t.Fatalf("radius %v second size %d selected first/largest group: %+v %v %v", radius, secondSize, c, found, err)
			}
		}
	}
}

func TestColorComponentGroupingDoesNotCountExpandedPixels(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	paintComponent(img, image.Rect(20, 30, 21, 31))
	paintComponent(img, image.Rect(25, 30, 26, 31))
	spec := groupComponentSpec()
	spec.ConnectRadius = .05
	if c, found, err := UniqueColorComponent(context.Background(), img, img.Bounds(), spec); err != nil || found {
		t.Fatalf("expanded pixels became signal support: %+v %v %v", c, found, err)
	}
}

func TestColorComponentGroupedCaptureCancellationDiscardsResult(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	img := &cancelComponentImage{Image: image.NewUniform(color.RGBA{255, 0, 0, 255}), cancel: cancel}
	c, found, err := UniqueColorComponent(ctx, img, image.Rect(0, 0, 100, 100), groupComponentSpec())
	if !errors.Is(err, context.Canceled) || found || !c.Box.Empty() {
		t.Fatalf("canceled grouping returned a signal: %+v %v %v", c, found, err)
	}
}

func TestColorComponentGroupingClipsToCurrentROI(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	// The large red area outside this ROI cannot supply missing signal support.
	paintComponent(img, image.Rect(0, 0, 15, 100))
	paintComponent(img, image.Rect(15, 30, 16, 31))
	spec := groupComponentSpec()
	spec.ConnectRadius = .05
	if c, found, err := UniqueColorComponent(context.Background(), img, image.Rect(15, 0, 200, 100), spec); err != nil || found {
		t.Fatalf("outside pixels joined the current ROI: %+v %v %v", c, found, err)
	}
}

type componentStepContext struct {
	context.Context
	checks int
	limit  int
}

func (c *componentStepContext) Err() error {
	c.checks++
	if c.checks >= c.limit {
		return context.Canceled
	}
	return nil
}

func TestColorComponentExpansionCancellationAndClippedEdges(t *testing.T) {
	for _, limit := range []int{1, 30, 125, 180} {
		ctx := &componentStepContext{Context: context.Background(), limit: limit}
		if mask, err := expandColorSupport(ctx, make([]bool, 80*60), 80, 60, 2); !errors.Is(err, context.Canceled) || mask != nil {
			t.Fatalf("expansion cancellation at check %d leaked support: %v %v", limit, mask != nil, err)
		}
	}
	for _, point := range []image.Point{{0, 0}, {5, 3}, {9, 6}} {
		original := make([]bool, 10*7)
		original[point.Y*10+point.X] = true
		expanded, err := expandColorSupport(context.Background(), original, 10, 7, 2)
		if err != nil {
			t.Fatal(err)
		}
		want := image.Rect(point.X-2, point.Y-2, point.X+3, point.Y+3).Intersect(image.Rect(0, 0, 10, 7))
		for i, on := range expanded {
			if on != image.Pt(i%10, i/10).In(want) || original[i] != (i == point.Y*10+point.X) {
				t.Fatalf("point %v pixel %d has wrong dilation or mutated original support", point, i)
			}
		}
	}
}
