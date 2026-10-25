package ocr

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
)

func TestSingleTemplateIgnoresTransparentBackground(t *testing.T) {
	tmpl := arrow()
	for _, bg := range []color.RGBA{{230, 30, 80, 255}, {20, 180, 210, 255}} {
		scene := image.NewRGBA(image.Rect(0, 0, 90, 60))
		draw.Draw(scene, scene.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)
		at := image.Pt(41, 23)
		draw.Draw(scene, tmpl.Bounds().Add(at), tmpl, image.Point{}, draw.Over)
		score, box, err := MatchTemplate(scene, tmpl, scene.Bounds())
		if err != nil || score != 1 || box.Min != at {
			t.Fatalf("masked match on %v: score=%f box=%v err=%v", bg, score, box, err)
		}
	}
}

func TestTransparentTemplateCannotLocateAnything(t *testing.T) {
	scene := noise(30, 20, 4)
	tmpl := image.NewNRGBA(image.Rect(0, 0, 5, 5))
	if _, _, err := MatchTemplate(scene, tmpl, scene.Bounds()); err == nil {
		t.Fatal("empty mask accepted by single matcher")
	}
	if _, _, _, err := MatchTemplateRotated(scene, tmpl, scene.Bounds(), 8); err == nil {
		t.Fatal("empty mask accepted by rotated matcher")
	}
}
