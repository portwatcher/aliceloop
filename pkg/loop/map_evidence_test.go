package loop

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type mapEvidenceDriver struct {
	*sim.MapWorld
	frames     [][]byte
	omitPNG    bool
	reusePNG   bool
	buffer     []byte
	reuseImage bool
	pixels     *image.RGBA
	source     image.Image
	mapCapture int
}

func (d *mapEvidenceDriver) KeyTap(ctx context.Context, key string) error {
	if key == "ESC" {
		d.mapCapture = len(d.frames) - 1
	}
	return d.MapWorld.KeyTap(ctx, key)
}

func (d *mapEvidenceDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	img, encoded, err := d.MapWorld.Screencap(ctx)
	if err != nil {
		return img, encoded, err
	}
	// Stamp each capture outside the template regions. Even successive map
	// frames that otherwise look identical must remain distinguishable.
	img.(draw.Image).Set(0, 0, color.RGBA{uint8(len(d.frames) + 1), 17, 29, 255})
	var buf bytes.Buffer
	if err = png.Encode(&buf, img); err != nil {
		return nil, nil, err
	}
	encoded = buf.Bytes()
	d.frames = append(d.frames, append([]byte(nil), encoded...))
	if d.reuseImage {
		// Model capture drivers that retain one pixel buffer for all frames.
		d.source = img
		if d.pixels == nil || d.pixels.Bounds() != img.Bounds() {
			d.pixels = image.NewRGBA(img.Bounds())
		}
		draw.Draw(d.pixels, d.pixels.Bounds(), img, img.Bounds().Min, draw.Src)
		img = d.pixels
	}
	if d.reusePNG {
		d.buffer = append(d.buffer[:0], encoded...)
		encoded = d.buffer
	}
	if d.omitPNG {
		encoded = nil
	}
	return img, encoded, err
}

func (d *mapEvidenceDriver) RecognizeROI(ctx context.Context, img image.Image, rect [4]float64, kind string) (string, []bridge.TextBlock, error) {
	if pixels, ok := img.(*image.RGBA); ok && pixels == d.pixels {
		// Preserve the simulator's text metadata for the current capture;
		// no previous capture's pixels or text are recovered here.
		img = d.source
	}
	return d.MapWorld.RecognizeROI(ctx, img, rect, kind)
}

func TestMapEvidenceUsesRecognitionFrameWithoutExtraCapture(t *testing.T) {
	for _, tc := range []struct {
		name, missing                 string
		omitPNG, reusePNG, reuseImage bool
	}{
		{"success", "", false, false, false},
		{"image-only driver", "", true, false, false},
		{"reused driver buffer", "", false, true, false},
		{"reused image pixels", "", false, false, true},
		{"reused image without PNG", "", true, false, true},
		{"reused pixels and PNG", "", false, true, true},
		{"missing player", "map_player", false, false, false},
		{"missing target", "bench_icon", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := func(publish bool) (*mapEvidenceDriver, []Event) {
				r := MapWalkRecipe()
				r.Escalation = &recipe.Escalation{StopOnly: true}
				world, templates := NewMapWalkWorld()
				world.Heading = 73
				if tc.missing != "" {
					wrong := image.NewRGBA(templates[tc.missing].Bounds())
					draw.Draw(wrong, wrong.Bounds(), &image.Uniform{color.RGBA{255, 0, 255, 255}}, image.Point{}, draw.Src)
					templates[tc.missing] = wrong
				}
				d := &mapEvidenceDriver{MapWorld: world, omitPNG: tc.omitPNG, reusePNG: tc.reusePNG, reuseImage: tc.reuseImage}
				var engine *Engine
				_, events, err := runScenario(context.Background(), io.Discard, tc.name, r, d, 1, func(e *Engine) {
					engine = e
					e.Templates = templates
					if !publish {
						e.Bus = nil
					}
				}, nil)
				if tc.missing == "" && !errors.Is(err, ErrTickLimit) || tc.missing != "" && (err == nil || !strings.Contains(err.Error(), "not found on the map")) {
					t.Fatalf("unexpected navigation result: %v", err)
				}
				state := engine.Blackboard.Snapshot()
				if tc.missing == "" && (!state.HeadingKnown || math.Abs(state.Heading-73) > 1) {
					t.Fatalf("map cone heading changed after the map-close capture: known=%t heading=%f", state.HeadingKnown, state.Heading)
				}
				return d, events
			}
			baseline, _ := run(false)
			d, events := run(true)
			if len(d.frames) != len(baseline.frames) {
				t.Fatalf("evidence added a capture: %d vs %d", len(d.frames), len(baseline.frames))
			}
			var evidence *Event
			for i := range events {
				if strings.HasPrefix(events[i].Kind, "map_fix") {
					if evidence != nil {
						t.Fatal("duplicate map evidence")
					}
					evidence = &events[i]
				}
			}
			if evidence == nil || evidence.State == nil || len(evidence.Frame) == 0 {
				t.Fatal("missing map image/readings")
			}
			// Safety observations may occur between opening/zooming steps.
			// The fix still uses the last frame before closing the map.
			if d.mapCapture < 2 || len(d.frames) <= d.mapCapture+1 || !bytes.Equal(evidence.Frame, d.frames[d.mapCapture]) || bytes.Equal(evidence.Frame, d.frames[0]) || bytes.Equal(evidence.Frame, d.frames[d.mapCapture+1]) {
				t.Fatal("evidence is not the map recognition frame")
			}
			if _, err := png.Decode(bytes.NewReader(evidence.Frame)); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"map_player", "bench_icon"} {
				reading, present := evidence.State.ROIReadings[name]
				if !present || (name == tc.missing) != (reading == "") {
					t.Fatalf("incorrect %s reading: %q", name, reading)
				}
			}
			if evidence.State.Navigation == nil {
				t.Fatal("missing navigation diagnostic status")
			}
			if tc.missing == "" {
				if evidence.Kind != "map_fix" || !evidence.State.PositionKnown || !evidence.State.HeadingKnown || evidence.State.Navigation.Fixes != 1 || len(evidence.State.TextBlocks) != 2 {
					t.Fatalf("invalid success evidence: %+v", evidence)
				}
			} else if evidence.Kind != "map_fix_error" || evidence.State.PositionKnown || evidence.State.HeadingKnown || evidence.State.Navigation.Arrived {
				t.Fatalf("failed frame masquerades as an accepted fix: %+v", evidence)
			}
		})
	}
}
