package loop

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"slices"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type playstyleDriver struct {
	*sim.Driver
	actor, phase, flash string
	counter, interrupt  bool
	keys                []string
	holds               []recipe.Step
}

func (d *playstyleDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	if d.phase == "COMBAT" && d.flash != "" {
		rect := [4]float64{.3, .3, .1, .1}
		col := color.RGBA{255, 224, 64, 255}
		if d.flash == "red" {
			rect[0] = .5
			col = color.RGBA{255, 64, 64, 255}
		}
		pixels, _ := bridge.PixelRect(img, rect)
		draw.Draw(img, pixels, &image.Uniform{col}, image.Point{}, draw.Src)
	}
	return img, nil, ctx.Err()
}

func (d *playstyleDriver) RecognizeROI(_ context.Context, _ image.Image, rect [4]float64, _ string) (string, []bridge.TextBlock, error) {
	if rect[1] == .02 {
		return d.actor, nil, nil
	}
	if rect[1] == .1 {
		return d.phase, nil, nil
	}
	if rect[0] == .7 && d.phase == "RECOVERING" && d.counter {
		return "READY", nil, nil
	}
	return "", nil, nil
}

func (d *playstyleDriver) KeyTap(_ context.Context, key string) error {
	d.keys = append(d.keys, key)
	switch key {
	case "RMB":
		d.phase = "RECOVERING"
	case "SPACE":
		d.phase = "DONE"
	case "LMB":
		if d.phase != "RECOVERING" || !d.counter {
			return errors.New("counter pressed without observed readiness")
		}
		d.phase = "DONE"
	}
	return nil
}

func (d *playstyleDriver) KeyHold(_ context.Context, key string, ms int) error {
	d.holds = append(d.holds, recipe.Step{Key: key, DurationMS: ms})
	if d.interrupt {
		d.flash = "gold"
	} else if key == "E" {
		d.phase = "DONE"
	}
	return nil
}

func TestPlaystyleSelectsActorSpecificFlashResponses(t *testing.T) {
	for _, tc := range []struct {
		actor, flash string
		want         []string
	}{
		{"甲", "gold", []string{"RMB", "LMB"}}, {"乙", "gold", []string{"SPACE"}},
		{"甲", "red", []string{"RMB", "LMB"}}, {"乙", "red", []string{"RMB", "LMB"}},
	} {
		r, err := recipe.Load("../planner/testdata/playstyle.alice.yaml")
		if err != nil {
			t.Fatal(err)
		}
		d := &playstyleDriver{Driver: sim.New(nil, 4), actor: tc.actor, phase: "COMBAT", flash: tc.flash, counter: true}
		res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 4}).Run(context.Background())
		if err != nil || !res.Completed || !slices.Equal(d.keys, tc.want) {
			t.Fatalf("actor=%s flash=%s keys=%v result=%+v err=%v", tc.actor, tc.flash, d.keys, res, err)
		}
	}
}

func TestPlaystyleKeepsChargeHoldsAndSkipsUnconfirmedCounters(t *testing.T) {
	for _, mode := range []string{"charge", "unknown", "missing_counter", "interrupted_charge"} {
		r, err := recipe.Load("../planner/testdata/playstyle.alice.yaml")
		if err != nil {
			t.Fatal(err)
		}
		d := &playstyleDriver{Driver: sim.New(nil, 4), actor: "甲", phase: "COMBAT"}
		if mode == "unknown" {
			d.actor = "unknown"
			d.flash = "gold"
		}
		if mode == "missing_counter" {
			d.flash = "red"
		}
		d.interrupt = mode == "interrupted_charge"
		res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 3}).Run(context.Background())
		if mode == "charge" {
			if err != nil || !res.Completed || len(d.holds) != 2 || d.holds[0].Key != "LMB" || d.holds[0].DurationMS != 1200 || d.holds[1].Key != "E" || d.holds[1].DurationMS != 900 {
				t.Fatalf("charge changed into taps/jitter: holds=%v result=%+v err=%v", d.holds, res, err)
			}
		} else if !errors.Is(err, ErrTickLimit) || res.Completed || slices.Contains(d.keys, "LMB") || slices.Contains(d.keys, "SPACE") {
			t.Fatalf("unknown cue assumed successful: mode=%s keys=%v result=%+v err=%v", mode, d.keys, res, err)
		}
	}
}
