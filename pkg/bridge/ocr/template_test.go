package ocr

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"math/rand"
	"testing"
)

// naiveMatch is the original exhaustive matcher, kept as the reference the
// accelerated search must agree with.
func naiveMatch(img, template image.Image, region image.Rectangle) (float64, image.Rectangle) {
	tb := template.Bounds()
	best := -1.0
	var match image.Rectangle
	for y := region.Min.Y; y <= region.Max.Y-tb.Dy(); y++ {
		for x := region.Min.X; x <= region.Max.X-tb.Dx(); x++ {
			sum, n := 0.0, 0.0
			for j := 0; j < tb.Dy(); j++ {
				for i := 0; i < tb.Dx(); i++ {
					r, g, b, _ := img.At(x+i, y+j).RGBA()
					rr, gg, bb, _ := template.At(tb.Min.X+i, tb.Min.Y+j).RGBA()
					sum += abs(int(r)-int(rr)) + abs(int(g)-int(gg)) + abs(int(b)-int(bb))
					n += 3 * 65535
				}
			}
			if score := 1 - sum/n; score > best {
				best, match = score, image.Rect(x, y, x+tb.Dx(), y+tb.Dy())
			}
		}
	}
	return best, match
}

func noise(w, h int, seed int64) *image.RGBA {
	rng := rand.New(rand.NewSource(seed))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(rng.Intn(256))
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	return img
}

func TestAcceleratedMatchAgreesWithExhaustiveSearch(t *testing.T) {
	img := noise(90, 60, 1)
	for _, at := range []image.Point{{0, 0}, {37, 21}, {78, 48}} {
		tmpl := image.NewRGBA(image.Rect(0, 0, 12, 12))
		draw.Draw(tmpl, tmpl.Bounds(), img, at, draw.Src)
		region := image.Rect(5, 3, 90, 60)
		if at.X < 5 {
			region = img.Bounds()
		}
		want, wantBox := naiveMatch(img, tmpl, region)
		got, gotBox, err := MatchTemplate(img, tmpl, region)
		if err != nil || math.Abs(got-want) > 1e-12 || gotBox != wantBox || gotBox.Min != at {
			t.Fatalf("at %v: got %.6f %v %v, want %.6f %v", at, got, gotBox, err, want, wantBox)
		}
	}
	if _, _, err := MatchTemplate(img, image.NewRGBA(image.Rect(0, 0, 100, 5)), img.Bounds()); err == nil {
		t.Fatal("oversized template accepted")
	}
}

// arrow draws a marker pointing up: a bar with a wider head.
func arrow() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 15, 15))
	white := color.RGBA{240, 240, 240, 255}
	for y := 2; y < 13; y++ {
		half := 1
		if y < 6 {
			half = y - 1
		}
		for x := 7 - half; x <= 7+half; x++ {
			img.Set(x, y, white)
		}
	}
	return img
}

func TestRotatedMatchReportsOrientation(t *testing.T) {
	scene := image.NewRGBA(image.Rect(0, 0, 80, 60))
	draw.Draw(scene, scene.Bounds(), &image.Uniform{color.RGBA{30, 60, 40, 255}}, image.Point{}, draw.Src)
	for _, deg := range []float64{0, 90, 135, 270} {
		marker := rotatedPlane(arrow(), deg)
		canvas := image.NewRGBA(scene.Bounds())
		copy(canvas.Pix, scene.Pix)
		for y := 0; y < marker.h; y++ {
			for x := 0; x < marker.w; x++ {
				if k := y*marker.w + x; marker.mask[k] {
					canvas.Set(40+x, 20+y, color.RGBA{uint8(marker.px[3*k] >> 8), uint8(marker.px[3*k+1] >> 8), uint8(marker.px[3*k+2] >> 8), 255})
				}
			}
		}
		score, box, angle, err := MatchTemplateRotated(canvas, arrow(), canvas.Bounds(), 8)
		if err != nil || score < .99 || box.Min != image.Pt(40, 20) || angle != deg {
			t.Fatalf("deg %v: score %.3f box %v angle %v err %v", deg, score, box, angle, err)
		}
	}
}

func TestColorDirectionPointsAlongTheCone(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	center := image.Pt(50, 50)
	cone := color.RGBA{120, 200, 255, 255}
	// A wedge of ±25° around 120° (down and to the left), 6–20 pixels out.
	for r := 6.0; r <= 20; r += .5 {
		for a := 95.0; a <= 145; a += 1 {
			s, c := math.Sincos(a * math.Pi / 180)
			img.Set(center.X+int(math.Round(r*c)), center.Y+int(math.Round(r*s)), cone)
		}
	}
	img.Set(50, 50, cone) // the marker itself lies inside the inner radius
	deg, n, err := ColorDirection(img, center, 4, 24, "#78c8ff", .05)
	if err != nil || n < 50 || math.Abs(deg-120) > 2 {
		t.Fatalf("deg %.2f n %d err %v", deg, n, err)
	}
	if _, n, _ := ColorDirection(img, image.Pt(5, 5), 2, 4, "#78c8ff", .05); n != 0 {
		t.Fatal("found a cone where none is drawn")
	}
}
