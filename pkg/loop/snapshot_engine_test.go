package loop

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type numericFrame struct {
	image.Image
	readings [5]string
}
type numericDriver struct {
	*sim.Driver
	phase, owned, items                   string
	inputs, connects                      int
	invalidBefore, invalidAfter, mismatch bool
}

func newNumericDriver() *numericDriver {
	return &numericDriver{Driver: sim.New(nil, 4), phase: "ready", owned: "10", items: "4"}
}
func (d *numericDriver) Connect(ctx context.Context) error {
	d.connects++
	return d.Driver.Connect(ctx)
}
func (d *numericDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	im, png, err := d.Driver.Screencap(ctx)
	owned := d.owned
	if d.invalidBefore && d.phase == "ready" || d.invalidAfter && d.phase == "done" {
		owned = "5/10"
	}
	return &numericFrame{im, [5]string{d.phase, owned, "2.5", "2", d.items}}, png, err
}
func (d *numericDriver) RecognizeROI(_ context.Context, im image.Image, rect [4]float64, _ string) (string, []bridge.TextBlock, error) {
	return im.(*numericFrame).readings[int(rect[0]*10+.1)], nil, nil
}
func (d *numericDriver) Tap(context.Context, int, int) error {
	d.inputs++
	d.phase, d.owned, d.items = "done", "5", "6"
	if d.mismatch {
		d.owned = "6"
	}
	return nil
}
func numericRecipe() *recipe.Recipe {
	r := &recipe.Recipe{Version: "1.0", Name: "observed_resource_delta", Target: recipe.Target{Driver: "sim"},
		Perception: recipe.Perception{ROIs: map[string]recipe.ROI{}},
		Stages: []recipe.Stage{
			{ID: "before", Until: &recipe.Condition{ROI: "phase", Equals: "ready"}, Snapshot: []string{"owned", "cost", "count", "items"}},
			{ID: "consume", Until: &recipe.Condition{ROI: "phase", Equals: "done"}},
			{ID: "verify", Until: &recipe.Condition{ROI: "phase", Equals: "done"}, VerifyDelta: []recipe.NumericDelta{
				{Snapshot: "before", ROI: "owned", Equals: recipe.NumericChange{AmountROI: "cost", FactorROI: "count", Sign: -1}},
				{Snapshot: "before", ROI: "items", Equals: recipe.NumericChange{AmountROI: "count"}},
			}},
		},
		Choices:    []recipe.Choice{{ID: "consume_once", Stage: "consume", When: &recipe.Condition{ROI: "phase", Equals: "ready"}, Steps: []recipe.Step{{Action: "tap", X: 100, Y: 100}}}},
		Escalation: &recipe.Escalation{StopOnly: true, NoChangeRepeats: 3},
	}
	for i, name := range []string{"phase", "owned", "cost", "count", "items"} {
		kind := "ocr_number"
		if i == 0 {
			kind = "ocr_text"
		}
		r.Perception.ROIs[name] = recipe.ROI{Type: kind, Rect: [4]float64{float64(i) / 10, 0, .1, 1}}
	}
	r.Defaults()
	return r
}
func numericEngine(d *numericDriver, path string) *Engine {
	return &Engine{Recipe: numericRecipe(), Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 10, StatePath: path}
}

func TestNumericStagesVerifyCapturedCostTimesCountAndCheckpoint(t *testing.T) {
	d, path := newNumericDriver(), filepath.Join(t.TempDir(), "progress.json")
	e := numericEngine(d, path)
	res, err := e.Run(context.Background())
	if err != nil || !res.Completed || d.inputs != 1 {
		t.Fatalf("result=%+v error=%v inputs=%d", res, err, d.inputs)
	}
	p, err := recipe.LoadProgress(path)
	if err != nil || p.StageIndex != 3 || p.NumericSnapshots["before"].Values["owned"] != "10" {
		t.Fatalf("checkpoint=%+v error=%v", p, err)
	}
}

func TestNumericStagesUnknownOrMismatchNeverContinue(t *testing.T) {
	for _, mode := range []string{"before", "after", "mismatch"} {
		t.Run(mode, func(t *testing.T) {
			d := newNumericDriver()
			d.invalidBefore, d.invalidAfter, d.mismatch = mode == "before", mode == "after", mode == "mismatch"
			e := numericEngine(d, "")
			res, err := e.Run(context.Background())
			wantInputs := 1
			if mode == "before" {
				wantInputs = 0
			}
			if !errors.Is(err, ErrNumericEvidence) || res.Completed || d.inputs != wantInputs {
				t.Fatalf("result=%+v error=%v inputs=%d", res, err, d.inputs)
			}
		})
	}
}

func TestNumericStagesResumeKeepsPreConsumptionBaseline(t *testing.T) {
	d, path := newNumericDriver(), filepath.Join(t.TempDir(), "progress.json")
	e := numericEngine(d, path)
	e.MaxTicks = 2
	if _, err := e.Run(context.Background()); !errors.Is(err, ErrTickLimit) || d.inputs != 1 {
		t.Fatal(err, d.inputs)
	}
	e = numericEngine(d, path)
	e.Resume = true
	if res, err := e.Run(context.Background()); err != nil || !res.Completed || d.inputs != 1 || e.numbers.snapshots["before"].Values["owned"] != "10" {
		t.Fatalf("result=%+v error=%v inputs=%d", res, err, d.inputs)
	}
}

func TestNumericStagesRejectDamagedHistoryBeforeConnecting(t *testing.T) {
	for _, mode := range []string{"missing", "malformed", "extra", "iteration"} {
		t.Run(mode, func(t *testing.T) {
			d, path := newNumericDriver(), filepath.Join(t.TempDir(), "progress.json")
			e := numericEngine(d, path)
			e.MaxTicks = 2
			if _, err := e.Run(context.Background()); !errors.Is(err, ErrTickLimit) {
				t.Fatal(err)
			}
			p, err := recipe.LoadProgress(path)
			if err != nil {
				t.Fatal(err)
			}
			s := p.NumericSnapshots["before"]
			switch mode {
			case "missing":
				p.NumericSnapshots = nil
			case "malformed":
				s.Values["owned"] = "5/10"
			case "extra":
				s.Values["undeclared"] = "1"
			case "iteration":
				s.Iteration = 1
				p.NumericSnapshots["before"] = s
			}
			if err = recipe.SaveProgress(path, p); err != nil {
				t.Fatal(err)
			}
			e = numericEngine(d, path)
			e.Resume = true
			if res, err := e.Run(context.Background()); !errors.Is(err, ErrNumericEvidence) || res.Completed || d.connects != 1 || d.inputs != 1 {
				t.Fatalf("result=%+v error=%v connects=%d inputs=%d", res, err, d.connects, d.inputs)
			}
		})
	}
}

func TestNumericSnapshotCheckpointFailurePreventsConsumption(t *testing.T) {
	d, dir := newNumericDriver(), t.TempDir()
	path := filepath.Join(dir, "is-directory")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	res, err := numericEngine(d, path).Run(context.Background())
	if err == nil || res.Completed || d.inputs != 0 {
		t.Fatalf("result=%+v error=%v inputs=%d", res, err, d.inputs)
	}
}
