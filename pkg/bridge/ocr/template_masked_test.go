package ocr

import (
	"context"
	"image"
	"math"
	"math/rand"
	"testing"
)

func TestMaskedBoundsPreserveExhaustiveBest(t *testing.T) {
	// Unlike exact-paste tests, these deliberately have no perfect match.
	// Every candidate must be ranked using its full visible RGB differences;
	// integral bounds may only reject candidates that cannot win.
	for seed := int64(0); seed < 30; seed++ {
		rng := rand.New(rand.NewSource(seed))
		src := toPlane(noise(47, 35, seed), image.Rect(0, 0, 47, 35))
		var tmpls []rgbPlane
		for i := 0; i < 5; i++ {
			tmpl := toPlane(noise(13, 11, seed+int64(100+i)), image.Rect(0, 0, 13, 11))
			tmpl.mask = make([]bool, tmpl.w*tmpl.h)
			for j := range tmpl.mask {
				tmpl.mask[j] = rng.Intn(4) != 0
			}
			tmpls = append(tmpls, tmpl)
		}
		want, at, k, err := exhaustive(context.Background(), src, tmpls)
		if err != nil {
			t.Fatal(err)
		}
		got, gotAt, gotK, err := maskedSearch(context.Background(), src, tmpls, -1, image.Point{}, 0)
		if err != nil || math.Abs(got-want) > 1e-12 || gotAt != at || gotK != k {
			t.Fatalf("seed %d: exact=%f %v %d bounded=%f %v %d err=%v", seed, want, at, k, got, gotAt, gotK, err)
		}
	}
}

func TestMaskedSearchCanceledBeforePerfectSeed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, _, err := maskedSearch(ctx, rgbPlane{}, nil, 1, image.Point{}, 0); err != context.Canceled {
		t.Fatalf("perfect seed suppressed cancellation: %v", err)
	}
}

func TestMaskedMinimumPreservesInclusiveBest(t *testing.T) {
	tmpl := arrow()
	scene := noise(37, 31, 123)
	want, wantBox, wantAngle, err := MatchTemplateRotatedContext(context.Background(), scene, tmpl, scene.Bounds(), 7)
	if err != nil || want <= 0 || want >= 1 {
		t.Fatalf("unexpected baseline: %f %v", want, err)
	}
	for _, minimum := range []float64{0, want - .01, want, math.Nextafter(want, 1), 1} {
		score, box, angle, err := MatchTemplateRotatedAboveContext(context.Background(), scene, tmpl, scene.Bounds(), 7, minimum)
		if err != nil {
			t.Fatal(err)
		}
		if minimum <= want {
			if score != want || box != wantBox || angle != wantAngle {
				t.Fatalf("minimum %f discarded the best: %f %v %f; want %f %v %f", minimum, score, box, angle, want, wantBox, wantAngle)
			}
		} else if score != 0 || !box.Empty() {
			t.Fatalf("below-minimum candidate accepted: %f %v", score, box)
		}
	}
}

func TestTemplateMinimumValidation(t *testing.T) {
	scene, tmpl := noise(30, 20, 15), arrow()
	for _, minimum := range []float64{-1, 1.1, math.NaN(), math.Inf(1)} {
		if _, _, err := MatchTemplateAboveContext(context.Background(), scene, tmpl, scene.Bounds(), minimum); err == nil {
			t.Fatalf("single matcher accepted minimum %f", minimum)
		}
		if _, _, _, err := MatchTemplateRotatedAboveContext(context.Background(), scene, tmpl, scene.Bounds(), 8, minimum); err == nil {
			t.Fatalf("rotated matcher accepted minimum %f", minimum)
		}
	}
}
