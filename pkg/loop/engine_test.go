package loop

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/planner"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestClosedLoopSelfTest(t *testing.T) {
	if e := SelfTest(context.Background(), io.Discard); e != nil {
		t.Fatal(e)
	}
}
func TestOrderedTasksCheckpointAndResume(t *testing.T) {
	r, e := recipe.Load("../../examples/gacha_daily.alice.yaml")
	if e != nil {
		t.Fatal(e)
	}
	r.Target.Driver = "sim"
	path := filepath.Join(t.TempDir(), "progress.json")
	engine := &Engine{Recipe: r, Driver: sim.New(nil, 4), Decider: decider.RuleHeuristicDecider{}, StatePath: path, MaxTicks: 1}
	result, e := engine.Run(context.Background())
	if !errors.Is(e, ErrTickLimit) || result.TasksCompleted != 1 {
		t.Fatalf("partial run=%+v err=%v", result, e)
	}
	progress, e := recipe.LoadProgress(path)
	if e != nil || progress.TaskIndex != 1 || progress.RecipeHash == "" {
		t.Fatalf("checkpoint=%+v err=%v", progress, e)
	}
	engine = &Engine{Recipe: r, Driver: sim.New(nil, 4), Decider: decider.RuleHeuristicDecider{}, StatePath: path, Resume: true, MaxTicks: 3}
	result, e = engine.Run(context.Background())
	if e != nil || !result.Completed || result.Ticks != 2 || result.TasksCompleted != 3 {
		t.Fatalf("resume replayed completed tasks: %+v %v", result, e)
	}
	r.Name = "changed"
	engine = &Engine{Recipe: r, Driver: sim.New(nil, 4), Decider: decider.RuleHeuristicDecider{}, StatePath: path, Resume: true}
	if _, e = engine.Run(context.Background()); e == nil {
		t.Fatal("accepted checkpoint from different recipe")
	}
}

type uiFixtureDriver struct {
	*sim.Driver
	caps       int
	popupClear bool
}

func (u *uiFixtureDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	u.caps++
	return u.Driver.Screencap(ctx)
}
func (u *uiFixtureDriver) RecognizeROI(_ context.Context, _ image.Image, r [4]float64, _ string) (string, []bridge.TextBlock, error) {
	if r[1] >= 0.5 {
		if u.caps >= 2 && !u.popupClear {
			return "Disconnected popup", []bridge.TextBlock{{Text: "Reconnect", Confidence: 0.98, X: 300, Y: 200, W: 100, H: 40}}, nil
		}
		return "", nil, nil
	}
	return "Start Challenge", []bridge.TextBlock{{Text: "Start Challenge", Confidence: 0.99, X: 100, Y: 80, W: 120, H: 40}}, nil
}
func (u *uiFixtureDriver) Tap(ctx context.Context, x, y int) error {
	if x >= 300 && x <= 400 {
		u.popupClear = true
	}
	return u.Driver.Tap(ctx, x, y)
}

func TestTapTextGroundingAndMidMacroExceptionRecovery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{
				"content": `{"reason":"dismiss popup","needs_user":false,"steps":[{"action":"tap","x":350,"y":220}]}`,
			}}},
		})
	}))
	defer srv.Close()

	rec := &recipe.Recipe{
		Version:     "1.0",
		Name:        "ui_tap_and_recover",
		Target:      recipe.Target{Driver: "sim", Platform: "android", ScreenWidth: 640, ScreenHeight: 360},
		Perception: recipe.Perception{TickIntervalMS: 50, ROIs: map[string]recipe.ROI{"menu": {Rect: [4]float64{0, 0, 1, 0.5}, Type: "ocr_text"}, "exception": {Rect: [4]float64{0, 0.5, 1, 0.5}, Type: "ocr_text"}}},
		Navigation:  recipe.Navigation{ArrivalRadius: 4, StuckThresholdDist: 0.6, StuckTicks: 2},
		Tasks:       []string{"enter_stage"},
		Choices: []recipe.Choice{{
			ID:          "enter_stage",
			Description: "Tap Start Challenge and confirm",
			Steps: []recipe.Step{
				{Action: "tap_text", Text: "Start Challenge", ROI: "menu"},
				{Action: "key_tap", Key: "SPACE"},
			},
		}},
	}
	rec.Defaults()
	drv := &uiFixtureDriver{Driver: sim.New(nil, 4)}
	eng := &Engine{
		Recipe:  rec,
		Driver:  drv,
		Decider: decider.RuleHeuristicDecider{},
		Planner: &planner.Planner{BaseURL: srv.URL, Model: "local"},
	}
	res, err := eng.Run(context.Background())
	if err != nil || !res.Completed || res.Recoveries != 1 || res.TasksCompleted != 1 {
		t.Fatalf("unexpected run result: %+v err=%v", res, err)
	}
	if len(drv.Taps()) < 2 {
		t.Fatalf("expected initial tap_text, recovery tap, and retry tap_text; got %+v", drv.Taps())
	}
}

type zzzSimDriver struct {
	*sim.Driver
	phase     string
	battery   int
	subCapt   int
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
		return "240/240", nil, nil
	}
	// Distinguish ROIs by their normalized coordinates in zzz_daily_battery.alice.yaml.
	switch {
	case r[0] == 0.76: // battery_charge
	case r[0] == 0.08: // menu_text
		switch z.phase {
		case "handbook":
			return "实战模拟室", []bridge.TextBlock{{Text: "实战模拟室", Confidence: 0.99, X: 600, Y: 400, W: 160, H: 50}}, nil
		case "cards":
			return "下一步", nil, nil
		case "deploy":
			return "出战", nil, nil
		}
	case r[0] == 0.52: // interact_prompt
		if z.phase == "console" {
			return "[F] 实战模拟", nil, nil
		}
	case r[0] == 0.20: // results_screen
		if z.phase == "results" {
			return "完成  再来一次", nil, nil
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
			z.battery -= 120
			z.phase = "results"
		}
	case "E":
		if z.phase == "combat_normal" {
			z.rotations++
			z.battery -= 120
			z.phase = "results"
		}
	}
	return nil
}

func (z *zzzSimDriver) Tap(_ context.Context, x, y int) error {
	switch z.phase {
	case "handbook":
		z.phase = "console"
	case "cards":
		z.phase = "deploy"
	case "deploy":
		z.phase = "combat_flash"
	case "results":
		if x == 1380 {
			z.phase = "combat_normal"
		}
	}
	return nil
}

func TestZZZDailyBatteryLoopAndMidComboReflex(t *testing.T) {
	rec, err := recipe.Load("../../examples/zzz_daily_battery.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	drv := &zzzSimDriver{Driver: sim.New(nil, 4), phase: "overworld", battery: 240}
	// Wrap RecognizeROI so battery_charge reflects drv.battery dynamically.
	eng := &Engine{
		Recipe:  rec,
		Driver:  &batteryOverrideDriver{zzzSimDriver: drv},
		Decider: decider.RuleHeuristicDecider{},
		MaxTicks: 25,
	}
	res, err := eng.Run(context.Background())
	if err != nil || !res.Completed {
		t.Fatalf("ZZZ daily battery run failed: res=%+v err=%v (phase=%s battery=%d)", res, err, drv.phase, drv.battery)
	}
	if res.Reflexes != 1 || drv.parries != 1 || drv.ultimates != 1 || drv.rotations != 1 {
		t.Fatalf("unexpected combat telemetry: res=%+v parries=%d ults=%d rotations=%d", res, drv.parries, drv.ultimates, drv.rotations)
	}
	if len(drv.keysDown) != 0 {
		t.Fatalf("held keys were not released on reflex interruption: %+v", drv.keysDown)
	}
}

type batteryOverrideDriver struct {
	*zzzSimDriver
}

func (b *batteryOverrideDriver) RecognizeROI(ctx context.Context, img image.Image, r [4]float64, kind string) (string, []bridge.TextBlock, error) {
	if kind == "ocr_number" {
		return jsonNumber(b.battery) + "/240", nil, nil
	}
	return b.zzzSimDriver.RecognizeROI(ctx, img, r, kind)
}

func jsonNumber(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
