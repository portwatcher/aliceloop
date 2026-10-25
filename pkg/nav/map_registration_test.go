package nav

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"
	"math/rand"
	"testing"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/math/f64"
)

func registrationTexture(bounds image.Rectangle, seed int64) *image.RGBA {
	rng := rand.New(rand.NewSource(seed))
	img := image.NewRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255})
		}
	}
	return img
}

func translatedMap(src image.Image, delta image.Point) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	draw.Draw(dst, dst.Bounds(), src, dst.Bounds().Min.Sub(delta), draw.Src)
	return dst
}

func TestMapRegistrationUsesDistributedTextureAndExcludesMarkers(t *testing.T) {
	for _, bounds := range []image.Rectangle{image.Rect(0, 0, 640, 480), image.Rect(50, 70, 690, 550)} {
		previous := registrationTexture(bounds, 1)
		target := image.Rect(310, 230, 330, 250).Add(bounds.Min)
		oldPlayer := target.Add(image.Pt(-25, -5))
		draw.Draw(previous, oldPlayer, image.NewUniform(color.RGBA{0, 200, 255, 255}), image.Point{}, draw.Src)
		for _, delta := range []image.Point{{-7, 4}, {17, -11}, {0, 0}} {
			current := translatedMap(previous, delta)
			newPlayer := target.Add(delta).Inset(-3)
			draw.Draw(current, newPlayer, image.NewUniform(color.RGBA{0, 200, 255, 255}), image.Point{}, draw.Src)
			r, err := RegisterMapTranslation(context.Background(), previous, current, target, []image.Rectangle{oldPlayer}, []image.Rectangle{newPlayer})
			if err != nil || r.Delta != delta || r.Support < 6 || r.MeanScore != 1 || r.ResidualPx != 0 {
				t.Fatalf("bounds=%v delta=%v registration=%+v err=%v", bounds, delta, r, err)
			}
		}
	}
}

func TestMapRegistrationRejectsUnprovenTransforms(t *testing.T) {
	base := registrationTexture(image.Rect(0, 0, 640, 480), 2)
	target := image.Rect(310, 230, 330, 250)
	for _, mode := range []string{"different scene", "zoom", "mixed translations", "blank", "repeated texture", "all excluded", "different size"} {
		t.Run(mode, func(t *testing.T) {
			previous := image.Image(base)
			current := translatedMap(base, image.Pt(-8, 5))
			var excluded []image.Rectangle
			switch mode {
			case "different scene":
				current = registrationTexture(base.Bounds(), 3)
			case "zoom":
				xdraw.CatmullRom.Scale(current, current.Bounds().Inset(-24), base, base.Bounds(), draw.Src, nil)
			case "mixed translations":
				right := image.Rect(320, 0, 640, 480)
				draw.Draw(current, right, base, right.Min.Sub(image.Pt(12, -7)), draw.Src)
			case "blank":
				previous = image.NewRGBA(base.Bounds())
				current = image.NewRGBA(base.Bounds())
			case "repeated texture":
				tile := registrationTexture(image.Rect(0, 0, 16, 16), 4)
				repeated := image.NewRGBA(base.Bounds())
				for y := 0; y < 480; y += 16 {
					for x := 0; x < 640; x += 16 {
						draw.Draw(repeated, image.Rect(x, y, x+16, y+16), tile, image.Point{}, draw.Src)
					}
				}
				previous, current = repeated, translatedMap(repeated, image.Pt(3, -2))
			case "all excluded":
				excluded = []image.Rectangle{base.Bounds()}
			case "different size":
				current = image.NewRGBA(image.Rect(0, 0, 800, 600))
			}
			if r, err := RegisterMapTranslation(context.Background(), previous, current, target, excluded, nil); err == nil {
				t.Fatalf("unproven transform accepted: %+v", r)
			}
		})
	}
}

func TestMapRegistrationToleratesSubpixelPan(t *testing.T) {
	texture := registrationTexture(image.Rect(0, 0, 64, 48), 5)
	previous := image.NewRGBA(image.Rect(0, 0, 640, 480))
	xdraw.CatmullRom.Scale(previous, previous.Bounds(), texture, texture.Bounds(), draw.Src, nil)
	current := image.NewRGBA(previous.Bounds())
	xdraw.CatmullRom.Transform(current, f64.Aff3{1, 0, -7.4, 0, 1, 3.6}, previous, previous.Bounds(), draw.Src, nil)
	r, err := RegisterMapTranslation(context.Background(), previous, current, image.Rect(310, 230, 330, 250), nil, nil)
	if err != nil || math.Abs(float64(r.Delta.X)+7.4) > 1 || math.Abs(float64(r.Delta.Y)-3.6) > 1 || r.Support < 6 {
		t.Fatalf("subpixel map movement lost: %+v %v", r, err)
	}
}

func TestMapRegistrationRejectsUndistributedOrConflictingSupport(t *testing.T) {
	for _, mode := range []string{"one row", "two translations", "minority consensus"} {
		var matches []mapPatchMatch
		for i := 0; i < 8; i++ {
			m := mapPatchMatch{at: image.Pt(40*(i%4), 80*(i/4)), delta: image.Pt(3, -2), score: .99}
			switch mode {
			case "one row":
				m.at.Y = 0
			case "two translations":
				if i%2 == 0 {
					m.delta.X += 10
				}
			}
			matches = append(matches, m)
		}
		candidates := len(matches)
		if mode == "minority consensus" {
			candidates = 16
		}
		if r, err := mapTranslationConsensus(matches, candidates, 20); err == nil {
			t.Fatalf("%s accepted %+v", mode, r)
		}
	}
}

func TestMapRegistrationCancellationAndInvalidFrames(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RegisterMapTranslation(ctx, nil, nil, image.Rectangle{}, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
	for _, img := range []image.Image{nil, image.NewRGBA(image.Rectangle{})} {
		if _, err := RegisterMapTranslation(context.Background(), img, img, image.Rectangle{}, nil, nil); err == nil {
			t.Fatal("invalid input accepted")
		}
	}
}
