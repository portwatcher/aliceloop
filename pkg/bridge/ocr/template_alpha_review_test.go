package ocr

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"
)

func sparseAlphaTemplate(size, step int) *image.NRGBA {
	tmpl := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 1; y < size; y += step {
		for x := 1; x < size; x += step {
			tmpl.SetNRGBA(x, y, color.NRGBA{uint8(30 + x*3), uint8(90 + y*2), uint8(x*7 + y*11), 255})
		}
	}
	return tmpl
}

func TestAlphaSparseMaskSurvivesCoarseSearch(t *testing.T) {
	// Every 4x4 template block has fewer than half opaque pixels. The full
	// search is large enough to activate the coarse path, far from the origin.
	tmpl := sparseAlphaTemplate(32, 4)
	scene := noise(640, 480, 128)
	at := image.Pt(411, 223)
	draw.Draw(scene, tmpl.Bounds().Add(at), tmpl, image.Point{}, draw.Over)
	score, box, err := MatchTemplate(scene, tmpl, scene.Bounds())
	if err != nil || score != 1 || box.Min != at {
		t.Fatalf("coarse pass lost visible support: score=%f box=%v err=%v", score, box, err)
	}
}

func TestAlphaLargeMaskSurvivesSampleStride(t *testing.T) {
	// Large templates normally sample even coordinates. All visible samples
	// here are odd; the matcher must not silently discard the whole icon.
	tmpl := sparseAlphaTemplate(65, 4)
	scene := noise(100, 100, 129)
	at := image.Pt(23, 17)
	draw.Draw(scene, tmpl.Bounds().Add(at), tmpl, image.Point{}, draw.Over)
	score, box, err := MatchTemplate(scene, tmpl, scene.Bounds())
	if err != nil || score != 1 || box.Min != at {
		t.Fatalf("sampling lost visible support: score=%f box=%v err=%v", score, box, err)
	}
}

func TestAlphaCoordinatesPreserveOffsetsAndScale(t *testing.T) {
	for _, scale := range []int{1, 2} {
		bounds := image.Rect(10, 20, 10+15*scale, 20+15*scale)
		tmpl := image.NewNRGBA(bounds)
		for y := 0; y < 15*scale; y++ {
			for x := 0; x < 15*scale; x++ {
				tmpl.Set(bounds.Min.X+x, bounds.Min.Y+y, arrow().At(x/scale, y/scale))
			}
		}
		scene := image.NewRGBA(image.Rect(100, 200, 220, 290))
		draw.Draw(scene, scene.Bounds(), image.NewUniform(color.RGBA{25, 80, 110, 255}), image.Point{}, draw.Src)
		at := image.Pt(151, 237)
		want := image.Rectangle{Min: at, Max: at.Add(bounds.Size())}
		draw.Draw(scene, want, tmpl, bounds.Min, draw.Over)
		region := image.Rect(107, 203, 220, 290)
		score, box, err := MatchTemplate(scene, tmpl, region)
		rotScore, rotBox, angle, rotErr := MatchTemplateRotated(scene, tmpl, region, 1)
		if err != nil || rotErr != nil || score != 1 || rotScore != score || box != want || rotBox != box || angle != 0 {
			t.Fatalf("scale=%d got %f %v/%f %v %f errors %v %v", scale, score, box, rotScore, rotBox, angle, err, rotErr)
		}
	}
}

func TestOpaqueTemplateKeepsPreviousPlaneResults(t *testing.T) {
	scene := noise(90, 60, 130)
	region := image.Rect(7, 9, 90, 60)
	tmpl := image.NewRGBA(image.Rect(10, 20, 22, 32))
	at := image.Pt(37, 21)
	draw.Draw(tmpl, tmpl.Bounds(), scene, at, draw.Src)
	want, offset, _, err := search(context.Background(), toPlane(scene, region), []rgbPlane{toPlane(tmpl, tmpl.Bounds())})
	if err != nil {
		t.Fatal(err)
	}
	score, box, err := MatchTemplate(scene, tmpl, region)
	if err != nil || math.Abs(score-want) > 1e-12 || box.Min != offset.Add(region.Min) || box.Min != at || box.Size() != tmpl.Bounds().Size() {
		t.Fatalf("opaque compatibility changed: score=%f want=%f box=%v err=%v", score, want, box, err)
	}
}

func TestPartialAlphaKeepsRotatedMaskConvention(t *testing.T) {
	tmpl := image.NewNRGBA(image.Rect(4, 7, 9, 8))
	for i, alpha := range []uint8{0, 127, 128, 254, 255} {
		tmpl.SetNRGBA(4+i, 7, color.NRGBA{200, 120, 80, alpha})
	}
	p := rotatedPlane(tmpl, 0)
	for i, want := range []bool{false, false, true, true, true} {
		if p.mask[i] != want {
			t.Fatalf("alpha cutoff changed at %d: %v", i, p.mask)
		}
	}
	// Compare the APIs on exactly the premultiplied RGB samples used by the
	// existing rotated matcher; this does not promise arbitrary compositing.
	scene := image.NewRGBA64(image.Rect(0, 0, 20, 6))
	at := image.Pt(7, 3)
	for i := 0; i < 5; i++ {
		r, g, b, _ := tmpl.At(4+i, 7).RGBA()
		scene.SetRGBA64(at.X+i, at.Y, color.RGBA64{uint16(r), uint16(g), uint16(b), 65535})
	}
	score, box, err := MatchTemplate(scene, tmpl, scene.Bounds())
	rotScore, rotBox, angle, rotErr := MatchTemplateRotated(scene, tmpl, scene.Bounds(), 1)
	if err != nil || rotErr != nil || score != 1 || score != rotScore || box != rotBox || box.Min != at || angle != 0 {
		t.Fatalf("partial alpha semantics differ: %f %v / %f %v %f errors %v %v", score, box, rotScore, rotBox, angle, err, rotErr)
	}
}
