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
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type mapEvidenceDriver struct {
	*sim.MapWorld
	frames   [][]byte
	omitPNG  bool
	reusePNG bool
	buffer   []byte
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
	if d.reusePNG {
		d.buffer = append(d.buffer[:0], encoded...)
		encoded = d.buffer
	}
	if d.omitPNG {
		encoded = nil
	}
	return img, encoded, err
}

func TestMapEvidenceUsesRecognitionFrameWithoutExtraCapture(t *testing.T) {
	for _, tc := range []struct {
		name, missing     string
		omitPNG, reusePNG bool
	}{
		{"success", "", false, false},
		{"image-only driver", "", true, false},
		{"reused driver buffer", "", false, true},
		{"missing player", "map_player", false, false},
		{"missing target", "bench_icon", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := func(publish bool) (*mapEvidenceDriver, []Event) {
				r := MapWalkRecipe()
				r.Escalation = &recipe.Escalation{StopOnly: true}
				world, templates := NewMapWalkWorld()
				if tc.missing != "" {
					wrong := image.NewRGBA(templates[tc.missing].Bounds())
					draw.Draw(wrong, wrong.Bounds(), &image.Uniform{color.RGBA{255, 0, 255, 255}}, image.Point{}, draw.Src)
					templates[tc.missing] = wrong
				}
				d := &mapEvidenceDriver{MapWorld: world, omitPNG: tc.omitPNG, reusePNG: tc.reusePNG}
				_, events, err := runScenario(context.Background(), io.Discard, tc.name, r, d, 1, func(e *Engine) {
					e.Templates = templates
					if !publish {
						e.Bus = nil
					}
				}, nil)
				if tc.missing == "" && !errors.Is(err, ErrTickLimit) || tc.missing != "" && (err == nil || !strings.Contains(err.Error(), "not found on the map")) {
					t.Fatalf("unexpected navigation result: %v", err)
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
			// The first capture is the world, then the map-open condition,
			// then the exact frame recognized for the fix, then map-close.
			if len(d.frames) < 4 || !bytes.Equal(evidence.Frame, d.frames[2]) || bytes.Equal(evidence.Frame, d.frames[0]) || bytes.Equal(evidence.Frame, d.frames[3]) {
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
				if evidence.Kind != "map_fix" || !evidence.State.PositionKnown || evidence.State.Navigation.Fixes != 1 || len(evidence.State.TextBlocks) != 2 {
					t.Fatalf("invalid success evidence: %+v", evidence)
				}
			} else if evidence.Kind != "map_fix_error" || evidence.State.PositionKnown || evidence.State.HeadingKnown || evidence.State.Navigation.Arrived {
				t.Fatalf("failed frame masquerades as an accepted fix: %+v", evidence)
			}
		})
	}
}
