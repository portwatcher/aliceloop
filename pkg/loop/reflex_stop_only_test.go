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
)

type terminalEvidenceDriver struct {
	*terminalDriver
	frame []byte
}

func (d *terminalEvidenceDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	img, _, err := d.terminalDriver.Screencap(ctx)
	if err != nil {
		return nil, nil, err
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return nil, nil, err
	}
	d.frame = append([]byte(nil), b.Bytes()...)
	return img, b.Bytes(), nil
}

func TestStandaloneTerminalReflexNeedsNoSuccessGoal(t *testing.T) {
	r := terminalRecipe()
	r.Stages, r.Choices = nil, r.Choices[:1]
	e, d := terminalEngine(r, "low ready")
	res, err := e.Run(context.Background())
	if !errors.Is(err, ErrReflexStopped) || res.Completed || res.StagesCompleted != 0 || d.phase != "outside" {
		t.Fatalf("result=%+v err=%v phase=%s", res, err, d.phase)
	}
}

func TestUnmatchedTerminalRecipeEmitsCurrentFrameWithoutRecaptureOrInput(t *testing.T) {
	r := terminalRecipe()
	r.Stages, r.Choices = nil, r.Choices[:1]
	e, base := terminalEngine(r, "unrecognized current page")
	d := &terminalEvidenceDriver{terminalDriver: base}
	e.Driver, e.Bus = d, actor.NewBus[Event]()
	ch, stop := e.Bus.Subscribe(32)
	res, err := e.Run(context.Background())
	stop()
	if err == nil || !strings.Contains(err.Error(), "no choice matches") || res.Completed || len(d.keys) != 0 || d.captures != 1 {
		t.Fatalf("result=%+v err=%v inputs=%v captures=%d", res, err, d.keys, d.captures)
	}
	proofs := 0
	for event := range ch {
		if event.Kind != "log" || !strings.HasPrefix(event.Message, "decision stopped: ") {
			continue
		}
		proofs++
		if event.State == nil || event.State.ROIReadings["status"] != "unrecognized current page" || !bytes.Equal(event.Frame, d.frame) {
			t.Fatalf("decision evidence was absent or stale: %+v", event)
		}
		if _, err := png.Decode(bytes.NewReader(event.Frame)); err != nil {
			t.Fatal(err)
		}
	}
	if proofs != 1 {
		t.Fatalf("got %d decision proofs", proofs)
	}
}
