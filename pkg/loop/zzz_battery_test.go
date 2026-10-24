package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"slices"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type zzzSimDriver struct {
	*sim.Driver
	phase     string
	battery   int
	stageCost int
	random    bool
	removed   int
	deployed  int
	taps      int
	costs     []int
	keysDown  map[string]bool
	parries   int
	ultimates int
	rotations int
}

func (z *zzzSimDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	draw.Draw(img, img.Bounds(), &image.Uniform{color.RGBA{18, 20, 26, 255}}, image.Point{}, draw.Src)
	if z.phase == "combat_flash" && z.keysDown["W"] {
		// Render a Gold Flash in the center combat ROI mid-combo while W is held down.
		flashRect := image.Rect(600, 300, 1100, 650)
		draw.Draw(img, flashRect, &image.Uniform{color.RGBA{255, 224, 64, 255}}, image.Point{}, draw.Src)
	}
	return img, nil, ctx.Err()
}

func (z *zzzSimDriver) RecognizeROI(_ context.Context, _ image.Image, r [4]float64, kind string) (string, []bridge.TextBlock, error) {
	if kind == "ocr_number" {
		switch r[0] {
		case 0.75:
			if z.phase == "cards" || z.phase == "edit" || z.phase == "overworld" {
				return fmt.Sprintf("%d/%d", z.battery, z.stageCost), nil, nil
			}
		case 0.565:
			if z.phase == "results" {
				return fmt.Sprintf("%d/%d", z.battery, z.stageCost), nil, nil
			}
		case 0.814:
			if z.phase == "cards" {
				return jsonNumber(z.stageCost), nil, nil
			}
		case 0.776:
			if z.phase == "edit" {
				return jsonNumber(z.stageCost), nil, nil
			}
		}
		return "", nil, nil
	}
	// Distinguish ROIs by their normalized coordinates in zzz_daily_battery.alice.yaml.
	switch {
	case r[0] == 0.18: // random_toggle
		if z.phase == "cards" {
			if z.random {
				return "随机敌人 ON", nil, nil
			}
			return "随机敌人 OFF", nil, nil
		}
	case r[0] == 0.12: // combat_hp
		if strings.HasPrefix(z.phase, "combat_") {
			return "11715/11715", nil, nil
		}
	case r[0] == 0.08: // menu_text
		switch z.phase {
		case "handbook":
			return "实战模拟室", []bridge.TextBlock{{Text: "实战模拟室", Confidence: 0.99, X: 600, Y: 400, W: 160, H: 50}}, nil
		case "cards":
			return "下一步", []bridge.TextBlock{{Text: "下一步", Confidence: .99, X: 1600, Y: 980, W: 180, H: 50}}, nil
		case "deploy":
			return "出战", []bridge.TextBlock{{Text: "出战", Confidence: .99, X: 1600, Y: 980, W: 180, H: 50}}, nil
		case "edit":
			return "保存方案", []bridge.TextBlock{{Text: "保存方案", Confidence: .99, X: 1600, Y: 980, W: 180, H: 50}}, nil
		case "recharge":
			return "恢复电量 储蓄电量 以太电池 菲林 确认 取消", nil, nil
		}
	case r[0] == 0.52: // interact_prompt
		if z.phase == "console" {
			return "[F] 实战模拟", nil, nil
		}
	case r[0] == 0.53: // results_screen
		if z.phase == "results" {
			return "完成  再来一次", []bridge.TextBlock{
				{Text: "再来一次", Confidence: .99, X: 1280, Y: 980, W: 180, H: 50},
				{Text: "完成", Confidence: .99, X: 1600, Y: 980, W: 180, H: 50},
			}, nil
		}
	case r[0] == 0.80: // ult_ready
		if z.phase == "combat_ult" {
			return "3000", nil, nil
		}
	}
	return "", nil, nil
}

func (z *zzzSimDriver) KeyDown(_ context.Context, key string) error {
	if z.keysDown == nil {
		z.keysDown = map[string]bool{}
	}
	z.keysDown[strings.ToUpper(key)] = true
	return nil
}

func (z *zzzSimDriver) KeyUp(_ context.Context, key string) error {
	if z.keysDown != nil {
		delete(z.keysDown, strings.ToUpper(key))
	}
	return nil
}

func (z *zzzSimDriver) KeyTap(_ context.Context, key string) error {
	switch strings.ToUpper(key) {
	case "F2":
		z.phase = "handbook"
	case "F":
		z.phase = "cards"
	case "SPACE":
		if z.phase == "combat_flash" {
			z.parries++
			z.phase = "combat_ult"
		}
	case "Q":
		if z.phase == "combat_ult" {
			z.ultimates++
			z.battery -= z.stageCost
			z.costs = append(z.costs, z.stageCost)
			z.phase = "results"
		}
	case "E":
		if z.phase == "combat_normal" {
			z.rotations++
			z.battery -= z.stageCost
			z.costs = append(z.costs, z.stageCost)
			z.phase = "results"
		}
	case "ESC":
		if z.phase == "recharge" {
			z.phase = "cards"
		}
	}
	return nil
}

func (z *zzzSimDriver) Tap(_ context.Context, x, y int) error {
	z.taps++
	switch z.phase {
	case "handbook":
		z.phase = "console"
	case "cards":
		if x >= 550 && x <= 560 && y > 1000 {
			z.random = !z.random
		} else if x < 500 {
			if z.random {
				return errors.New("randomized full-stage mode must be disabled before editing the final stage")
			}
			z.phase = "edit"
		} else if z.battery >= z.stageCost {
			z.phase = "deploy"
		} else {
			return fmt.Errorf("attempted unaffordable stage: battery=%d cost=%d", z.battery, z.stageCost)
		}
	case "edit":
		if x > 1500 {
			z.phase = "cards"
		} else {
			wantY := map[int]int{100: 810, 80: 657, 60: 502, 40: 345}[z.stageCost]
			if x < 349 || x > 355 || y < wantY-3 || y > wantY+3 {
				return fmt.Errorf("wrong selected card at %d,%d for cost %d", x, y, z.stageCost)
			}
			z.stageCost -= 20
			z.removed++
		}
	case "deploy":
		z.deployed++
		if z.deployed == 1 {
			z.phase = "combat_flash"
		} else {
			z.phase = "combat_normal"
		}
	case "results":
		if x >= 1280 && x <= 1460 {
			z.phase = "combat_normal"
		} else {
			z.phase = "cards"
		}
	case "recharge":
		return errors.New("refill dialog must be dismissed without a click")
	}
	return nil
}

func TestZZZDailyBatteryLoopAndMidComboReflex(t *testing.T) {
	rec, err := recipe.Load("../../examples/zzz_daily_battery.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	drv := &zzzSimDriver{Driver: sim.New(nil, 4), phase: "overworld", battery: 240, stageCost: 100, random: true}
	eng := &Engine{
		Recipe:   rec,
		Driver:   drv,
		Decider:  decider.RuleHeuristicDecider{},
		MaxTicks: 40,
	}
	res, err := eng.Run(context.Background())
	if err != nil || !res.Completed {
		t.Fatalf("ZZZ daily battery run failed: res=%+v err=%v (phase=%s battery=%d)", res, err, drv.phase, drv.battery)
	}
	if res.Reflexes != 1 || drv.parries != 1 || drv.ultimates != 1 || drv.rotations != 2 {
		t.Fatalf("unexpected combat telemetry: res=%+v parries=%d ults=%d rotations=%d", res, drv.parries, drv.ultimates, drv.rotations)
	}
	if drv.battery != 0 || !slices.Equal(drv.costs, []int{100, 100, 40}) || drv.removed != 3 {
		t.Fatalf("daily battery was not cleared with an affordable final stage: battery=%d costs=%v removed=%d", drv.battery, drv.costs, drv.removed)
	}
	if len(drv.keysDown) != 0 {
		t.Fatalf("held keys were not released on reflex interruption: %+v", drv.keysDown)
	}
}

func jsonNumber(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestZZZRefillDialogIsCancelledWithoutSpendingItems(t *testing.T) {
	rec, err := recipe.Load("../../examples/zzz_daily_battery.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	drv := &zzzSimDriver{Driver: sim.New(nil, 4), phase: "recharge", battery: 40, stageCost: 100}
	eng := &Engine{Recipe: rec, Driver: drv, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 1}
	result, err := eng.Run(context.Background())
	if !errors.Is(err, ErrTickLimit) || result.Completed || drv.phase != "cards" || drv.taps != 0 || drv.battery != 40 {
		t.Fatalf("refill was not cancelled safely: %+v, phase=%s taps=%d battery=%d err=%v", result, drv.phase, drv.taps, drv.battery, err)
	}
}

func TestZZZUnknownScreenDoesNotStartCombat(t *testing.T) {
	rec, err := recipe.Load("../../examples/zzz_daily_battery.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	drv := &zzzSimDriver{Driver: sim.New(nil, 4), phase: "unknown", battery: 240, stageCost: 100}
	eng := &Engine{Recipe: rec, Driver: drv, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 1}
	result, err := eng.Run(context.Background())
	if !errors.Is(err, ErrTickLimit) || result.Completed || drv.taps != 0 || len(drv.keysDown) != 0 || drv.rotations != 0 {
		t.Fatalf("unknown screen received combat input: %+v err=%v", result, err)
	}
}

func TestZZZFinalStageUsesOnlyAffordableCards(t *testing.T) {
	for _, battery := range []int{20, 40, 60, 80, 99} {
		t.Run(jsonNumber(battery), func(t *testing.T) {
			rec, err := recipe.Load("../../examples/zzz_daily_battery.alice.yaml")
			if err != nil {
				t.Fatal(err)
			}
			drv := &zzzSimDriver{Driver: sim.New(nil, 4), phase: "cards", battery: battery, stageCost: 100, random: true}
			eng := &Engine{Recipe: rec, Driver: drv, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 30}
			result, err := eng.Run(context.Background())
			cost := battery / 20 * 20
			if err != nil || !result.Completed || drv.battery != battery-cost || !slices.Equal(drv.costs, []int{cost}) || drv.removed != (100-cost)/20 {
				t.Fatalf("unaffordable or incomplete final stage: result=%+v remaining=%d costs=%v removed=%d err=%v", result, drv.battery, drv.costs, drv.removed, err)
			}
		})
	}
}
