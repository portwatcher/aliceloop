package ocr

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"

	xdraw "golang.org/x/image/draw"
)

func TestMaskedTemplateResizeRetainsColorsAcrossBackgrounds(t *testing.T) {
	tmpl := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	for y := 3; y < 37; y++ {
		for x := 3; x < 37; x++ {
			if x > 13 && x < 26 || y > 13 && y < 26 {
				tmpl.SetNRGBA(x, y, color.NRGBA{220, 170, 40, 255})
			}
		}
	}
	for _, factor := range []float64{.8, 1.6} {
		for _, bg := range []color.RGBA{{30, 80, 110, 255}, {230, 20, 150, 255}} {
			scene := image.NewRGBA(image.Rect(0, 0, 140, 110))
			draw.Draw(scene, scene.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)
			at := image.Pt(50, 40)
			draw.Draw(scene, tmpl.Bounds().Add(at), tmpl, image.Point{}, draw.Over)
			live := image.NewRGBA(image.Rect(0, 0, int(140*factor), int(110*factor)))
			xdraw.CatmullRom.Scale(live, live.Bounds(), scene, scene.Bounds(), xdraw.Src, nil)
			scaled := ResizeTemplate(tmpl, image.Pt(int(40*factor), int(40*factor)))
			score, box, err := MatchTemplate(live, scaled, live.Bounds())
			want := image.Pt(int(50*factor), int(40*factor))
			if err != nil || score < .97 || math.Abs(float64(box.Min.X-want.X)) > 1 || math.Abs(float64(box.Min.Y-want.Y)) > 1 {
				t.Fatalf("scale %.1f background %v: score=%f box=%v expected %v err=%v", factor, bg, score, box, want, err)
			}
		}
	}
}

func TestOpaqueTemplateResizeKeepsCatmullRom(t *testing.T) {
	tmpl := noise(19, 13, 77)
	for _, size := range []image.Point{{15, 10}, {30, 21}} {
		got := ResizeTemplate(tmpl, size)
		want := image.NewRGBA(image.Rectangle{Max: size})
		xdraw.CatmullRom.Scale(want, want.Bounds(), tmpl, tmpl.Bounds(), xdraw.Src, nil)
		for y := 0; y < size.Y; y++ {
			for x := 0; x < size.X; x++ {
				if got.At(x, y) != want.At(x, y) {
					t.Fatalf("opaque interpolation changed at %v", image.Pt(x, y))
				}
			}
		}
	}
}

func TestDownscaledEmptyMaskIsRejected(t *testing.T) {
	tmpl := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	tmpl.SetNRGBA(19, 19, color.NRGBA{230, 170, 80, 255})
	scaled := ResizeTemplate(tmpl, image.Pt(8, 8))
	scene := noise(50, 40, 78)
	if _, _, err := MatchTemplate(scene, scaled, scene.Bounds()); err == nil {
		t.Fatal("resampling an unsupported sparse mask fabricated a match")
	}
}
