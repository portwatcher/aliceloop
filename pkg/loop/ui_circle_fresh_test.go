package loop

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

type circleFrameDriver struct {
	bridge.TargetDriver // Only capture and recognition may be called by this test.
	t                   *testing.T
	frames              []image.Image
	readings            []string
	captures            int
}

func (d *circleFrameDriver) Screencap(context.Context) (image.Image, []byte, error) {
	d.t.Helper()
	if d.captures >= len(d.frames) {
		d.t.Fatal("selector captured an extra frame")
	}
	img := d.frames[d.captures]
	d.captures++
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, nil, err
	}
	return img, buf.Bytes(), nil
}

func (d *circleFrameDriver) RecognizeROI(_ context.Context, img image.Image, _ [4]float64, kind string) (string, []bridge.TextBlock, error) {
	d.t.Helper()
	if d.captures == 0 || img != d.frames[d.captures-1] {
		d.t.Fatal("recognition used a different capture")
	}
	if kind == "ocr_number" {
		// Derive the index from pixels supplied to recognition, not from a
		// retained state or the next capture in the driver's sequence.
		r, _, _, _ := img.At(0, 0).RGBA()
		return d.readings[int(r/257)-1], nil, nil
	}
	return "Rewards Balance", []bridge.TextBlock{
		{Text: "Rewards", Confidence: 1, X: 70, Y: 30, W: 100, H: 20},
		{Text: "Balance", Confidence: 1, X: 70, Y: 300, W: 100, H: 20},
	}, nil
}

func TestUICirclePipelineUsesFreshIndexAndPixels(t *testing.T) {
	base, err := png.Decode(bytes.NewReader(circleSelectorFrame(t, 4)))
	if err != nil {
		t.Fatal(err)
	}
	d := &circleFrameDriver{t: t, readings: []string{"1", "3", "", "2/4"}}
	for i := range d.readings {
		img := image.NewRGBA(base.Bounds())
		draw.Draw(img, img.Bounds(), base, image.Pt(-20*i, 0), draw.Src)
		img.SetRGBA(0, 0, color.RGBA{uint8(i + 1), 0, 0, 255})
		d.frames = append(d.frames, img)
	}
	e := circleSelectorEngine()
	e.Driver = d
	e.names = sortedROINames(e.Recipe)
	for i, reading := range d.readings {
		obs, err := e.perceive(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		state := e.Blackboard.Observe(obs.readings, time.Unix(int64(i+1), 0))
		if state.ROIReadings["claimed"] != reading {
			t.Fatalf("retained a stale index: %v", state.ROIReadings)
		}
		a, reason, err := e.uiAction(context.Background(), state, nil, obs.png)
		if err != nil {
			t.Fatal(err)
		}
		if i < 2 {
			if reason != "" || a == nil || a.block == nil {
				t.Fatalf("fresh index rejected: action=%+v reason=%s", a, reason)
			}
			index := []int{1, 3}[i]
			want := image.Pt(100+100*index+20*i, 150)
			b := a.block
			if !want.In(image.Rect(b.X, b.Y, b.X+b.W, b.Y+b.H)) {
				t.Fatalf("selection combined different captures: got=%+v want=%v", b, want)
			}
		} else if a != nil || reason == "" {
			t.Fatalf("invalid fresh reading %q reused a prior index: %+v %q", reading, a, reason)
		}
		if d.captures != i+1 {
			t.Fatalf("selection added an unrelated capture: %d", d.captures)
		}
	}
}
