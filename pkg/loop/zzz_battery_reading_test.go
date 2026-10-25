package loop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type noisyBatteryDriver struct {
	*zzzSimDriver
	missingSetup  bool
	missingResult bool
}

func (d *noisyBatteryDriver) RecognizeROI(ctx context.Context, img image.Image, rect [4]float64, kind string) (string, []bridge.TextBlock, error) {
	if kind == "ocr_number" && rect[0] == .75 && (d.phase == "cards" || d.phase == "edit") {
		if d.missingSetup {
			return "4", nil, nil
		}
		return fmt.Sprintf("4 %d/%d", d.battery, d.stageCost), nil, nil
	}
	if kind == "ocr_number" && rect[0] == .565 && d.missingResult {
		return "D/40", nil, nil
	}
	return d.zzzSimDriver.RecognizeROI(ctx, img, rect, kind)
}

func TestZZZIconCannotFinishWithSpendableBattery(t *testing.T) {
	r, err := recipe.Load("../../examples/zzz_daily_battery.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d := &noisyBatteryDriver{zzzSimDriver: &zzzSimDriver{Driver: sim.New(nil, 4), phase: "cards", battery: 39, stageCost: 40}, missingResult: true}
	res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 30}).Run(context.Background())
	if err != nil || !res.Completed || d.battery != 19 || d.deployed != 1 || d.removed != 1 {
		t.Fatalf("noisy icon caused false completion: %+v err=%v battery=%d deployments=%d", res, err, d.battery, d.deployed)
	}
}

func TestZZZUnreadableSetupBalanceCannotDeployOrComplete(t *testing.T) {
	r, err := recipe.Load("../../examples/zzz_daily_battery.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d := &noisyBatteryDriver{zzzSimDriver: &zzzSimDriver{Driver: sim.New(nil, 4), phase: "cards", battery: 39, stageCost: 40}, missingSetup: true}
	res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 3}).Run(context.Background())
	if !errors.Is(err, ErrTickLimit) || res.Completed || d.deployed != 0 || d.taps != 0 {
		t.Fatalf("unreadable balance was trusted: %+v err=%v taps=%d", res, err, d.taps)
	}
}
