package loop

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/actor"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestUIFocusEvidenceFreezesFrameAndReadings(t *testing.T) {
	for _, hasPNG := range []bool{false, true} {
		img := image.NewRGBA(image.Rect(0, 0, 32, 32))
		img.Set(1, 1, color.White)
		var encoded bytes.Buffer
		if hasPNG {
			if err := png.Encode(&encoded, img); err != nil {
				t.Fatal(err)
			}
		}
		obs := observation{img: img, png: encoded.Bytes(), readings: map[string]string{recipe.UIFocusReading: "F:Craft"}}
		bus := actor.NewBus[Event]()
		ch, closeSub := bus.Subscribe(4)
		e := Engine{Recipe: focusRecipe(), Bus: bus, Blackboard: blackboard.New(recipe.Navigation{})}
		if err := e.emitUIFocus(obs, "observed"); err != nil {
			t.Fatal(err)
		}
		obs.readings[recipe.UIFocusReading] = "changed"
		clear(obs.png)
		img.Set(1, 1, color.Black)
		event := <-ch
		closeSub()
		got, err := png.Decode(bytes.NewReader(event.Frame))
		if err != nil || event.State.ROIReadings[recipe.UIFocusReading] != "F:Craft" {
			t.Fatalf("mutable focus evidence: error=%v state=%+v", err, event.State)
		}
		r, _, _, _ := got.At(1, 1).RGBA()
		if r != 0xffff {
			t.Fatal("focus evidence used later pixels")
		}
	}
}

func TestUIFocusKnownScreenNeedsFreshRecognizedHint(t *testing.T) {
	for _, mode := range []string{"fresh", "missing", "stale", "not focus"} {
		r := focusRecipe()
		r.Escalation.UnknownScreenMS = 1000
		e := Engine{Recipe: r, Blackboard: blackboard.New(recipe.Navigation{})}
		e.esc.cfg = r.Escalation.Effective()
		start := time.Unix(100, 0)
		e.beginEscalationStage(start)
		e.worldObservedAt = start.Add(2 * time.Second)
		readings := map[string]string{recipe.UIFocusReading: "F:Craft"}
		switch mode {
		case "missing":
			e.focusState().progress = "F:Craft" // Retained metadata cannot renew freshness.
			readings[recipe.UIFocusReading] = ""
		case "stale":
			e.worldObservedAt = start
		case "not focus":
			r.Stages[0].UI.Focus = nil
		}
		problem, _ := e.detectProblem(e.Blackboard.Snapshot(), readings, start.Add(2*time.Second), 0, nil)
		if mode == "fresh" && problem != "" || mode != "fresh" && !strings.Contains(problem, "no known screen") {
			t.Fatalf("%s: %s", mode, problem)
		}
	}
}

func TestUIFocusFailureKeepsFreshInputFrame(t *testing.T) {
	d := &focusDriver{Driver: sim.New(nil, 1), labels: []string{"One", "Craft"}, mode: "fresh missing"}
	bus := actor.NewBus[Event]()
	ch, closeSub := bus.Subscribe(32)
	defer closeSub()
	_, err := (&Engine{Recipe: focusRecipe(), Driver: d, Decider: decider.RuleHeuristicDecider{}, Bus: bus, MaxTicks: 3}).Run(context.Background())
	if err == nil || d.wheels != 0 || len(d.keys) != 0 {
		t.Fatalf("fresh failure sent input: error=%v wheels=%d keys=%v", err, d.wheels, d.keys)
	}
	for len(ch) > 0 {
		event := <-ch
		if event.Kind == "ui_focus" && strings.Contains(event.Message, "fresh focus input stopped") {
			img, err := png.Decode(bytes.NewReader(event.Frame))
			if err != nil {
				t.Fatal(err)
			}
			r, _, _, _ := img.At(0, 0).RGBA()
			if r != 2*257 || event.State.ROIReadings["screen"] != "One Craft" {
				t.Fatalf("failure kept stale frame/readings: red=%d state=%+v", r, event.State)
			}
			return
		}
	}
	t.Fatal("fresh focus failure lacks screenshot evidence")
}
