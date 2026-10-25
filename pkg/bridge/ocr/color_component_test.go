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

func componentSpec() recipe.ColorComponent {
	return recipe.ColorComponent{Hue: [2]float64{330, 350}, MinSaturation: .7, MinValue: .7, MinArea: .002, MaxArea: .1}
}

func TestColorComponentUsesConnectedSupportAndUniqueCandidates(t *testing.T) {
	for _, kind := range []string{"single", "none", "two", "too large", "dim", "unsaturated"} {
		t.Run(kind, func(t *testing.T) {
			img := image.NewRGBA(image.Rect(50, 70, 250, 190))
			box := image.Rect(120, 100, 130, 115)
			signal := color.RGBA{240, 20, 90, 255}
			switch kind {
			case "none":
				box = image.Rect(120, 100, 121, 101)
			case "too large":
				box = img.Bounds()
			case "dim":
				signal = color.RGBA{80, 7, 30, 255}
			case "unsaturated":
				signal = color.RGBA{240, 230, 235, 255}
			}
			draw.Draw(img, box, image.NewUniform(signal), image.Point{}, draw.Src)
			if kind == "two" {
				draw.Draw(img, box.Add(image.Pt(60, 0)), image.NewUniform(signal), image.Point{}, draw.Src)
			}
			c, found, err := UniqueColorComponent(context.Background(), img, img.Bounds(), componentSpec())
			if kind == "two" {
				if err == nil || found || !c.Box.Empty() {
					t.Fatalf("ambiguous signal selected: %+v %v %v", c, found, err)
				}
			} else if kind == "single" {
				if err != nil || !found || c.Box != box || c.Pixels != 150 {
					t.Fatalf("current connected signal lost: %+v %v %v", c, found, err)
				}
			} else if err != nil || found {
				t.Fatalf("invalid signal accepted: %+v %v %v", c, found, err)
			}
		})
	}
}

func TestColorComponentEightConnectivityHueWrapAndScale(t *testing.T) {
	for _, scale := range []int{1, 2, 4} {
		img := image.NewRGBA(image.Rect(0, 0, 100*scale, 100*scale))
		for i := 0; i < 10; i++ {
			draw.Draw(img, image.Rect((20+i)*scale, (20+i)*scale, (21+i)*scale, (21+i)*scale), image.NewUniform(color.RGBA{250, 0, 0, 255}), image.Point{}, draw.Src)
		}
		spec := componentSpec()
		spec.Hue, spec.MinArea = [2]float64{350, 10}, .0005
		c, found, err := UniqueColorComponent(context.Background(), img, img.Bounds(), spec)
		if err != nil || !found || c.Box != image.Rect(20*scale, 20*scale, 30*scale, 30*scale) || c.Pixels != 10*scale*scale || c.Fraction != .001 {
			t.Fatalf("scale %d disconnected diagonal or changed area: %+v %v %v", scale, c, found, err)
		}
	}
}

type cancelComponentImage struct {
	image.Image
	cancel context.CancelFunc
	calls  int
}

func (i *cancelComponentImage) At(x, y int) color.Color {
	i.calls++
	if i.calls == 50 {
		i.cancel()
	}
	return i.Image.At(x, y)
}

func TestColorComponentCancellationDiscardsPartialResult(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	img := &cancelComponentImage{Image: image.NewUniform(color.RGBA{240, 20, 90, 255}), cancel: cancel}
	c, found, err := UniqueColorComponent(ctx, img, image.Rect(0, 0, 100, 100), componentSpec())
	if !errors.Is(err, context.Canceled) || found || !c.Box.Empty() || img.calls > 100 {
		t.Fatalf("partial capture escaped cancellation: %+v %v %v calls=%d", c, found, err, img.calls)
	}
}

type componentBoundsImage struct {
	image.Image
	bounds image.Rectangle
}

func (i componentBoundsImage) Bounds() image.Rectangle { return i.bounds }

func TestColorComponentRejectsPixelIndexOverflowBeforeAllocation(t *testing.T) {
	img := componentBoundsImage{Image: image.NewUniform(color.Black), bounds: image.Rect(0, 0, int(^uint(0)>>1)/2, 3)}
	c, found, err := UniqueColorComponent(context.Background(), img, img.Bounds(), componentSpec())
	if err == nil || found || !c.Box.Empty() {
		t.Fatalf("pixel-index overflow accepted: %+v %v %v", c, found, err)
	}
}
