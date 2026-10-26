package loop

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"testing"
	"time"
)

type countedSamplingTemplate struct {
	*image.RGBA
	reads  int
	onRead func()
}

func (t *countedSamplingTemplate) At(x, y int) color.Color {
	t.reads++
	if t.onRead != nil {
		t.onRead()
	}
	return t.RGBA.At(x, y)
}

func TestHalfPixelMapProofReusesOnlyOwnedCompleteCapture(t *testing.T) {
	scene, raw, box := samplingFixture(20)
	tmpl := &countedSamplingTemplate{RGBA: raw}
	e, roi := samplingEngine(tmpl)
	frame := samplingMapFrame(scene)
	first, err := e.mapHalfPixelMatches(context.Background(), &frame, "target", roi)
	if err != nil || len(first) != 1 {
		t.Fatalf("first scan: %+v %v", first, err)
	}
	pixels := raw.Bounds().Dx() * raw.Bounds().Dy()
	if tmpl.reads != pixels*2 {
		t.Fatalf("expected fingerprint and one preparation, got %d reads", tmpl.reads)
	}
	first[0].Box = image.Rectangle{}
	// Drivers may reuse their buffer after capture. This frame owns a copy.
	draw.Draw(scene, scene.Bounds(), image.Black, image.Point{}, draw.Src)
	tmpl.reads = 0
	second, err := e.mapHalfPixelMatches(context.Background(), &frame, "target", roi)
	if err != nil || len(second) != 1 || second[0].Box != box || tmpl.reads != pixels {
		t.Fatalf("owned proof was rescanned/mutated: %+v %v reads=%d", second, err, tmpl.reads)
	}
	// The same driver pointer on a NEW capture must not inherit that proof.
	next := samplingMapFrame(scene)
	tmpl.reads = 0
	missing, err := e.mapHalfPixelMatches(context.Background(), &next, "target", roi)
	if err != nil || len(missing) != 0 || tmpl.reads != pixels*2 {
		t.Fatalf("new capture inherited old target: %+v %v reads=%d", missing, err, tmpl.reads)
	}
	tmpl.reads = 0
	missing, err = e.mapHalfPixelMatches(context.Background(), &next, "target", roi)
	if err != nil || len(missing) != 0 || tmpl.reads != pixels {
		t.Fatalf("complete empty result not reused: %+v %v reads=%d", missing, err, tmpl.reads)
	}
}

func TestHalfPixelMapProofInvalidatesOnEffectiveInputs(t *testing.T) {
	for _, change := range []string{"image", "roi", "time", "template"} {
		t.Run(change, func(t *testing.T) {
			scene, raw, _ := samplingFixture(20)
			tmpl := &countedSamplingTemplate{RGBA: raw}
			e, roi := samplingEngine(tmpl)
			frame := samplingMapFrame(scene)
			if _, err := e.mapHalfPixelMatches(context.Background(), &frame, "target", roi); err != nil {
				t.Fatal(err)
			}
			owned := frame.frozenImage
			want := 1
			switch change {
			case "image":
				frame.Image = image.NewRGBA(scene.Bounds())
				want = 0
			case "roi":
				roi.Threshold = .995
			case "time":
				frame.capturedAt = frame.capturedAt.Add(time.Nanosecond)
			case "template":
				draw.Draw(raw, raw.Bounds(), image.White, image.Point{}, draw.Src)
				want = 0
			}
			tmpl.reads = 0
			matches, err := e.mapHalfPixelMatches(context.Background(), &frame, "target", roi)
			if err != nil || len(matches) != want || tmpl.reads != 2*raw.Bounds().Dx()*raw.Bounds().Dy() {
				t.Fatalf("stale proof after %s: %+v %v reads=%d", change, matches, err, tmpl.reads)
			}
			if change == "image" && frame.frozenImage == owned {
				t.Fatal("replacement Image retained old owned pixels")
			}
		})
	}
}

func TestHalfPixelMapProofHashesEffectiveScaledTemplate(t *testing.T) {
	scene, raw, _ := samplingFixture(20)
	e, roi := samplingEngine(raw)
	e.Recipe.Target.ScreenWidth, e.Recipe.Target.ScreenHeight = 160, 120
	// Templates are immutable after engine load; the proof binds the effective
	// resized pixels actually used by that engine, not a mutable source promise.
	scaled := e.scaledTemplate("target", raw, scene.Bounds()).(*image.RGBA)
	frame := samplingMapFrame(scene)
	if _, err := e.mapHalfPixelMatches(context.Background(), &frame, "target", roi); err != nil {
		t.Fatal(err)
	}
	old := frame.templateProofs["target"].template
	draw.Draw(scaled, scaled.Bounds(), image.White, image.Point{}, draw.Src)
	if _, err := e.mapHalfPixelMatches(context.Background(), &frame, "target", roi); err != nil {
		t.Fatal(err)
	}
	if frame.templateProofs["target"].template == old {
		t.Fatal("effective resized template mutation retained proof")
	}
}

func TestHalfPixelMapProofCannotReturnAfterCancellation(t *testing.T) {
	scene, raw, _ := samplingFixture(20)
	tmpl := &countedSamplingTemplate{RGBA: raw}
	e, roi := samplingEngine(tmpl)
	frame := samplingMapFrame(scene)
	if _, err := e.mapHalfPixelMatches(context.Background(), &frame, "target", roi); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tmpl.onRead = cancel
	if matches, err := e.mapHalfPixelMatches(ctx, &frame, "target", roi); !errors.Is(err, context.Canceled) || len(matches) != 0 {
		t.Fatalf("cancelled proof access returned targets: %+v %v", matches, err)
	}
}
