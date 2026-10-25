package loop

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type requiredUIDriver struct {
	*sim.Driver
	frames          []image.Image
	values, screens []string
	blocks          [][]bridge.TextBlock
	captures        int
	taps            []image.Point
	tapFrames       []int
	done            bool
}

func (d *requiredUIDriver) Screencap(context.Context) (image.Image, []byte, error) {
	i := min(d.captures, len(d.frames)-1)
	d.captures++
	var buf bytes.Buffer
	_ = png.Encode(&buf, d.frames[i])
	return d.frames[i], buf.Bytes(), nil
}

func (d *requiredUIDriver) RecognizeROI(_ context.Context, img image.Image, rect [4]float64, kind string) (string, []bridge.TextBlock, error) {
	r, _, _, _ := img.At(0, 0).RGBA()
	i := int(r/257) - 1
	if kind == "ocr_number" {
		if rect[0] == .1 {
			return []string{"0", "2"}[min(i, 1)], nil, nil
		}
		return d.values[i], nil, nil
	}
	if d.done {
		return "Done", []bridge.TextBlock{{Text: "Done", X: 20, Y: 20, W: 60, H: 20, Confidence: 1}}, nil
	}
	return d.screens[i], d.blocks[i], nil
}

func (d *requiredUIDriver) Tap(_ context.Context, x, y int) error {
	d.taps = append(d.taps, image.Pt(x, y))
	d.tapFrames = append(d.tapFrames, d.captures)
	d.done = true
	return nil
}

type uiRequireDecider struct{ calls int }

func (*uiRequireDecider) Name() string { return "fixture" }

func (d *uiRequireDecider) RankChoices(_ context.Context, _, _ string, choices []recipe.Choice) ([]decider.ScoredChoice, error) {
	d.calls++
	for _, c := range choices {
		if strings.Contains(c.Description, `"Go"`) {
			return only(c.ID, "fixture selected Go"), nil
		}
	}
	return only(choices[0].ID, "fixture"), nil
}

func TestUIRequireUsesFinalFrameForGuardAndTarget(t *testing.T) {
	for _, method := range []string{"path", "rank", "circle", "rightmost"} {
		modes := []string{"shifted", "initial false", "fresh false", "fresh missing", "fresh malformed", "fresh hazard", "fresh complete", "fresh target missing"}
		if method == "circle" || method == "rightmost" {
			modes = append(modes, "fresh missing peer", "fresh extra peer", "fresh forbidden endpoint")
		}
		for _, mode := range modes {
			t.Run(method+"/"+mode, func(t *testing.T) {
				g := &recipe.UIGoal{Goal: "Go", Require: &recipe.Condition{ROI: "eligible", Equals: "1"}}
				r := &recipe.Recipe{Version: "1.0", Name: "guarded-ui", Target: recipe.Target{Driver: "sim"}, Perception: recipe.Perception{ROIs: map[string]recipe.ROI{
					"screen": {Type: "screen_text", Rect: [4]float64{0, 0, 1, 1}}, "eligible": {Type: "ocr_number", Rect: [4]float64{0, 0, .1, .1}},
				}}, Stages: []recipe.Stage{{ID: "open", UI: g, Until: &recipe.Condition{ROI: "screen", Contains: "Done"}}}, Escalation: &recipe.Escalation{StopOnly: true, Anomalies: []recipe.Anomaly{{ID: "security", NeedsUser: true, When: recipe.Condition{ROI: "screen", Contains: "VERIFY"}}}}}
				d := &requiredUIDriver{Driver: sim.New(nil, 1), values: []string{"1", "1"}, screens: []string{"Menu Go Other", "Menu Go Other"}}
				for i := 0; i < 2; i++ {
					im := image.NewRGBA(image.Rect(0, 0, 800, 450))
					blocks := []bridge.TextBlock{{Text: "Go", X: 50 + 200*i, Y: 100, W: 80, H: 20, Confidence: 1}, {Text: "Other", X: 400, Y: 100, W: 80, H: 20, Confidence: 1}}
					if method == "circle" || method == "rightmost" {
						base, err := png.Decode(bytes.NewReader(circleSelectorFrame(t, 4)))
						if err != nil {
							t.Fatal(err)
						}
						draw.Draw(im, im.Bounds(), base, image.Pt(-20*i, 0), draw.Src)
						blocks = []bridge.TextBlock{{Text: "Rewards", X: 70, Y: 30, W: 100, H: 20, Confidence: 1}, {Text: "Balance", X: 70, Y: 300, W: 100, H: 20, Confidence: 1}}
						d.screens[i] = "Rewards Balance"
					}
					im.SetRGBA(0, 0, color.RGBA{uint8(i + 1), 0, 0, 255})
					d.frames = append(d.frames, im)
					d.blocks = append(d.blocks, blocks)
				}
				if method == "path" {
					g.Path = []string{"Go"}
				}
				if method == "circle" {
					g.Selector = &recipe.UISelector{Shape: "circle", Below: "Rewards", Above: "Balance", Order: "leftmost", ExpectedCount: 4, IndexROI: "claimed"}
					r.Perception.ROIs["claimed"] = recipe.ROI{Type: "ocr_number", Rect: [4]float64{.1, 0, .1, .1}}
				}
				if method == "rightmost" {
					g.Selector = &recipe.UISelector{Shape: "circle", Below: "Rewards", Above: "Balance", Order: "rightmost", Group: "aligned_peers", ExpectedCount: 4}
				}
				switch mode {
				case "initial false":
					d.values[0] = "0"
				case "fresh false":
					d.values[1] = "0"
				case "fresh missing":
					d.values[1] = ""
				case "fresh malformed":
					d.values[1] = "1/2"
				case "fresh hazard":
					d.screens[1] = "VERIFY"
				case "fresh complete":
					d.screens[1] = "Done"
					d.values[1] = ""
				case "fresh target missing":
					d.blocks[1] = nil
				case "fresh missing peer", "fresh extra peer":
					count := 3
					if mode == "fresh extra peer" {
						count = 5
					}
					changed, decodeErr := png.Decode(bytes.NewReader(circleSelectorFrame(t, count)))
					if decodeErr != nil {
						t.Fatal(decodeErr)
					}
					im := d.frames[1].(*image.RGBA)
					draw.Draw(im, im.Bounds(), changed, image.Pt(0, 0), draw.Src)
					im.SetRGBA(0, 0, color.RGBA{2, 0, 0, 255})
				case "fresh forbidden endpoint":
					g.Avoid = []string{"Purchase"}
					x := 300
					if method == "rightmost" {
						x = 400
					}
					d.blocks[1] = append(d.blocks[1], bridge.TextBlock{Text: "Purchase", X: x, Y: 145, W: 40, H: 12, Confidence: 1})
				}
				r.Defaults()
				model := &uiRequireDecider{}
				e := &Engine{Recipe: r, Driver: d, Decider: model, MaxTicks: 5, NoRecovery: true}
				res, err := e.Run(context.Background())
				wantTap := mode == "shifted"
				if (len(d.taps) == 1) != wantTap || len(d.taps) > 1 {
					t.Fatalf("inputs=%v err=%v", d.taps, err)
				}
				if wantTap {
					want := image.Pt(290, 110)
					if method == "circle" {
						want = image.Pt(320, 150)
					}
					if method == "rightmost" {
						want = image.Pt(420, 150)
					}
					if abs(d.taps[0].X-want.X) > 4 || abs(d.taps[0].Y-want.Y) > 4 || d.tapFrames[0] != 2 {
						t.Fatalf("stale/mixed frame tap=%v at capture%v want=%v", d.taps, d.tapFrames, want)
					}
					if method == "circle" && e.Blackboard.Snapshot().LastAction != "ui_tap:circle row index 2 of 4" {
						t.Fatalf("history used stale selection: %q", e.Blackboard.Snapshot().LastAction)
					}
					if method == "rank" && e.Blackboard.Snapshot().LastAction != "ui_tap:Go" {
						t.Fatalf("ranked intent changed spelling: %q", e.Blackboard.Snapshot().LastAction)
					}
					if method == "rightmost" && e.Blackboard.Snapshot().LastAction != "ui_tap:rightmost circle" {
						t.Fatalf("wrong extreme history ID: %q", e.Blackboard.Snapshot().LastAction)
					}
				}
				wantComplete := mode == "shifted" || mode == "fresh complete"
				if res.Completed != wantComplete || (err == nil) != wantComplete {
					t.Fatalf("result=%+v err=%v", res, err)
				}
				if (method != "rank" || mode == "initial false") && model.calls != 0 {
					t.Fatalf("unexpected model calls=%d", model.calls)
				}
			})
		}
	}
}

type requiredFocusDriver struct {
	*focusDriver
	values []string
}

func (d *requiredFocusDriver) RecognizeROI(ctx context.Context, img image.Image, r [4]float64, kind string) (string, []bridge.TextBlock, error) {
	if kind == "ocr_number" {
		v, _, _, _ := img.At(0, 0).RGBA()
		return d.values[min(int(v/257)-1, len(d.values)-1)], nil, nil
	}
	return d.focusDriver.RecognizeROI(ctx, img, r, kind)
}
func TestUIRequireRechecksEveryFocusInput(t *testing.T) {
	for _, mode := range []string{"wheel denied", "activate denied", "second input denied"} {
		t.Run(mode, func(t *testing.T) {
			r := focusRecipe()
			r.Perception.ROIs["eligible"] = recipe.ROI{Type: "ocr_number", Rect: [4]float64{0, 0, .1, .1}}
			r.Stages[0].UI.Require = &recipe.Condition{ROI: "eligible", Equals: "1"}
			d := &requiredFocusDriver{focusDriver: &focusDriver{Driver: sim.New(nil, 1), labels: []string{"One", "Craft"}}, values: []string{"1", "0"}}
			if mode == "activate denied" {
				d.selected = 1
			}
			if mode == "second input denied" {
				d.values = []string{"1", "1", "1", "0"}
			}
			res, err := (&Engine{Recipe: r, Driver: d, Decider: &uiRequireDecider{}, MaxTicks: 5}).Run(context.Background())
			wantWheels := 0
			if mode == "second input denied" {
				wantWheels = 1
			}
			if err == nil || res.Completed || len(d.keys) != 0 || d.wheels != wantWheels || !strings.Contains(err.Error(), "ui.require") {
				t.Fatalf("result=%+v err=%v wheels=%d keys=%v", res, err, d.wheels, d.keys)
			}
		})
	}
}

func TestUIRequirePreservesSeparatelyGuardedChoice(t *testing.T) {
	r := focusRecipe()
	r.Stages[0].UI.Require = &recipe.Condition{ROI: "screen", Contains: "Not this page"}
	r.Choices = []recipe.Choice{{ID: "separate", Stage: "open", When: &recipe.Condition{ROI: "screen", Contains: "One"}, Steps: []recipe.Step{{Action: "key_tap", Key: "H"}}}}
	d := &focusDriver{Driver: sim.New(nil, 1), labels: []string{"One", "Craft"}, mode: "missing"}
	res, err := (&Engine{Recipe: r, Driver: d, Decider: &uiRequireDecider{}, MaxTicks: 5}).Run(context.Background())
	if err != nil || !res.Completed || len(d.keys) != 1 || d.keys[0] != "H" || d.wheels != 0 {
		t.Fatalf("separate authorization changed: result=%+v err=%v keys=%v", res, err, d.keys)
	}
}
