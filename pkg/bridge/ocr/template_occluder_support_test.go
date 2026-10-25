package ocr

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
)

func TestPossibleOccluderSupportContainsCertainTransforms(t *testing.T) {
	source := image.NewNRGBA(image.Rect(17, 23, 26, 32))
	for y := 1; y < 8; y++ {
		for x := 1; x <= y; x++ {
			source.SetNRGBA(17+x, 23+y, color.NRGBA{R: 80, A: 255})
		}
	}
	source.SetNRGBA(24, 24, color.NRGBA{R: 20, A: 1})
	for _, size := range []image.Point{{7, 7}, {9, 9}, {13, 13}, {11, 6}} {
		for _, angle := range []float64{0, 45, 90, 100, 270} {
			possible, err := OccluderPossibleSupport(context.Background(), source, size, angle)
			if err != nil {
				t.Fatal(err)
			}
			certain := rotatedPlane(ResizeTemplate(source, size), angle)
			for i, supported := range certain.mask {
				if supported && possible.AlphaAt(i%size.X, i/size.X).A == 0 {
					t.Fatalf("size %v angle%v lost certain pixel %d", size, angle, i)
				}
			}
		}
	}
}

func TestPossibleOccluderSupportPreservesPartialAlphaAndExactQuarterTurns(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 5, 5))
	source.SetNRGBA(1, 2, color.NRGBA{R: 255, A: 1})
	for _, tc := range []struct {
		angle float64
		point image.Point
	}{{0, image.Pt(1, 2)}, {90, image.Pt(2, 1)}, {180, image.Pt(3, 2)}, {270, image.Pt(2, 3)}} {
		mask, err := OccluderPossibleSupport(context.Background(), source, image.Pt(5, 5), tc.angle)
		if err != nil {
			t.Fatal(err)
		}
		for y := 0; y < 5; y++ {
			for x := 0; x < 5; x++ {
				if (mask.AlphaAt(x, y).A > 0) != (image.Pt(x, y) == tc.point) {
					t.Fatalf("angle %v invented or removed support at %d,%d", tc.angle, x, y)
				}
			}
		}
	}
}

func TestPossibleOccluderSupportScaleKeepsPositiveFootprints(t *testing.T) {
	source := image.NewAlpha(image.Rect(0, 0, 3, 3))
	source.SetAlpha(1, 1, color.Alpha{A: 1})
	mask, err := OccluderPossibleSupport(context.Background(), source, image.Pt(6, 6), 0)
	if err != nil {
		t.Fatal(err)
	}
	for y := 0; y < 6; y++ {
		for x := 0; x < 6; x++ {
			if (mask.AlphaAt(x, y).A > 0) != image.Pt(x, y).In(image.Rect(1, 1, 5, 5)) {
				t.Fatalf("positive source footprint lost or padded at %d,%d", x, y)
			}
		}
	}
}

func TestPossibleOccluderSupportRejectsInvalidAndCancelledWork(t *testing.T) {
	source := image.NewAlpha(image.Rect(0, 0, 10, 10))
	for _, tc := range []struct {
		image image.Image
		size  image.Point
		angle float64
	}{{nil, image.Pt(10, 10), 0}, {source, image.Pt(0, 10), 0}, {source, image.Pt(10, 10), math.NaN()}, {source, image.Pt(10, 10), math.Inf(1)}, {source, image.Pt(int(^uint(0)>>1), 2), 0}} {
		if mask, err := OccluderPossibleSupport(context.Background(), tc.image, tc.size, tc.angle); err == nil || mask != nil {
			t.Fatalf("invalid transform accepted: %+v %v", tc, err)
		}
	}
	for _, limit := range []int{1, 5, 15, 25, 32} {
		ctx := &componentStepContext{Context: context.Background(), limit: limit}
		if mask, err := OccluderPossibleSupport(ctx, source, image.Pt(10, 10), 45); !errors.Is(err, context.Canceled) || mask != nil {
			t.Fatalf("check %d returned canceled partial support: %v", limit, err)
		}
	}
}
