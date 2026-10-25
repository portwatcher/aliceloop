package loop

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/actor"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type relationFrameDriver struct{ *freshTextDriver }

func (d relationFrameDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	img, _, err := d.freshTextDriver.Screencap(ctx)
	if err != nil {
		return nil, nil, err
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, nil, err
	}
	return img, out.Bytes(), nil
}

func TestTextRelationFailureRetainsRejectingFrameEvidence(t *testing.T) {
	e, d := freshTextEngine(func(frame int) []bridge.TextBlock {
		b := relationBlocks()
		b = append(b, bridge.TextBlock{Text: "Confirm", X: 100, Y: 20, W: 80, H: 20})
		if frame >= 5 {
			b[2].Text = "Changed materials"
		}
		return b
	})
	e.Driver = relationFrameDriver{d}
	e.Recipe.Choices[0].Steps[1] = recipe.Step{Action: "tap_text", Text: "Make", ROI: "status", TextRelation: &recipe.TextRelation{Below: "Make materials"}}
	e.Bus = actor.NewBus[Event]()
	events, _ := e.Bus.Subscribe(64)
	_, err := e.Run(context.Background())
	e.Bus.Close()
	if !errors.Is(err, ErrReflexStopped) || len(d.taps) != 0 {
		t.Fatalf("err=%v taps=%v", err, d.taps)
	}
	found := false
	for event := range events {
		if event.Kind != "input_guard" || !strings.HasPrefix(event.Message, "tap_text relation stopped:") {
			continue
		}
		img, err := png.Decode(bytes.NewReader(event.Frame))
		if err != nil {
			t.Fatal(err)
		}
		r, _, _, _ := img.At(0, 0).RGBA()
		if r>>8 != 5 || event.State == nil || !strings.Contains(event.State.ROIReadings["status"], "Changed materials") || event.State.TextBlocks != nil {
			t.Fatalf("rejection must retain frame 5 and only its readings: frame=%d state=%+v", r>>8, event.State)
		}
		found = true
	}
	if !found {
		t.Fatal("relation rejection did not emit its current frame")
	}
}

func relationBlocks() []bridge.TextBlock {
	return []bridge.TextBlock{
		{Text: "Make", X: 10, Y: 10, W: 50, H: 20},
		{Text: "Make quantity", X: 160, Y: 45, W: 100, H: 20},
		{Text: "Make materials", X: 100, Y: 85, W: 100, H: 20},
		{Text: "Make", X: 240, Y: 140, W: 50, H: 20},
	}
}

func TestTextBelowAnchorKeepsUniqueButtonAtMultipleScales(t *testing.T) {
	for _, scale := range []int{1, 2, 4} {
		blocks := relationBlocks()
		for i := range blocks {
			b := &blocks[i]
			b.X, b.Y, b.W, b.H = b.X*scale, b.Y*scale, b.W*scale, b.H*scale
		}
		got, err := textBelowAnchor("Make", " make   MATERIALS ", blocks, image.Rect(0, 0, 320*scale, 180*scale))
		if err != nil || got != blocks[3] {
			t.Fatalf("scale=%d got=%+v err=%v", scale, got, err)
		}
	}
}

func TestTextBelowAnchorRejectsMissingAmbiguousTouchingAndMalformed(t *testing.T) {
	for name, edit := range map[string]func([]bridge.TextBlock) []bridge.TextBlock{
		"missing anchor":   func(b []bridge.TextBlock) []bridge.TextBlock { b[2].Text = "Other"; return b },
		"partial anchor":   func(b []bridge.TextBlock) []bridge.TextBlock { b[2].Text += " details"; return b },
		"duplicate anchor": func(b []bridge.TextBlock) []bridge.TextBlock { a := b[2]; a.X += 20; return append(b, a) },
		"duplicate target": func(b []bridge.TextBlock) []bridge.TextBlock { a := b[3]; a.X -= 80; return append(b, a) },
		"touching":         func(b []bridge.TextBlock) []bridge.TextBlock { b[3].Y = b[2].Y + b[2].H; return b },
		"overlapping":      func(b []bridge.TextBlock) []bridge.TextBlock { b[3].Y = b[2].Y + 1; return b },
		"target outside":   func(b []bridge.TextBlock) []bridge.TextBlock { b[3].X = 315; return b },
		"anchor outside":   func(b []bridge.TextBlock) []bridge.TextBlock { b[2].W = 1000; return b },
		"malformed above":  func(b []bridge.TextBlock) []bridge.TextBlock { b[0].H = -1; return b },
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := textBelowAnchor("Make", "Make materials", edit(relationBlocks()), image.Rect(0, 0, 320, 180)); err == nil {
				t.Fatalf("unsafe selection=%+v", got)
			}
		})
	}
	b := relationBlocks()
	duplicate := b[2]
	duplicate.Text, duplicate.Confidence = "MAKE  materials", .8
	b = append(b, duplicate, b[3])
	if _, err := textBelowAnchor("Make", "Make materials", b, image.Rect(0, 0, 320, 180)); err != nil {
		t.Fatal("same physical boxes should deduplicate", err)
	}
}

func TestTextRelationFreshAnchorGuardAndTargetShareCapture(t *testing.T) {
	for _, mode := range []string{"valid", "missing", "wrong page", "security", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			e, d := freshTextEngine(func(frame int) []bridge.TextBlock {
				b := relationBlocks()
				b = append(b, bridge.TextBlock{Text: "Confirm", X: 100, Y: 20, W: 80, H: 20})
				if frame >= 5 {
					switch mode {
					case "missing":
						b[2].Text = "Other materials"
					case "wrong page":
						b[len(b)-1].Text = "Other page"
					case "security":
						b = append(b, bridge.TextBlock{Text: "verify", X: 100, Y: 110, W: 60, H: 20})
					}
				}
				return b
			})
			e.Recipe.Choices[0].Steps[1] = recipe.Step{Action: "tap_text", Text: "Make", ROI: "status",
				TextRelation: &recipe.TextRelation{Below: "Make materials"}, Require: &recipe.Condition{ROI: "status", Contains: "Confirm"}}
			reads := 0
			d.onRead = func(frame int) {
				if frame == 5 {
					reads++
					if mode == "cancel" {
						cancel()
					}
				}
			}
			res, err := e.Run(ctx)
			if !errors.Is(err, ErrReflexStopped) || res.Completed || reads != 1 {
				t.Fatalf("result=%+v err=%v reads=%d", res, err, reads)
			}
			if mode == "valid" {
				if len(d.taps) != 1 || !d.taps[0].In(image.Rect(240, 140, 290, 160)) {
					t.Fatalf("wrong target: %v", d.taps)
				}
			} else if len(d.taps) != 0 {
				t.Fatalf("changed frame still authorized input: %v", d.taps)
			}
			if mode == "security" && !strings.Contains(err.Error(), "user action required") {
				t.Fatal(err)
			}
			if mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		})
	}
}
