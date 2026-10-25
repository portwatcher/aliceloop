package loop

import (
	"context"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type hudTextDriver struct {
	*sim.Driver
	frames           []image.Image
	blocks           [][]bridge.TextBlock
	captures, inputs int
}

func (d *hudTextDriver) Screencap(context.Context) (image.Image, []byte, error) {
	i := min(d.captures, len(d.frames)-1)
	d.captures++
	return d.frames[i], nil, nil
}

func (d *hudTextDriver) RecognizeROI(_ context.Context, im image.Image, rect [4]float64, mode string) (string, []bridge.TextBlock, error) {
	i := min(d.captures-1, len(d.frames)-1)
	if im != d.frames[i] || rect != [4]float64{0, 0, 1, 1} || mode != "ocr_text" {
		panic("text navigation blended/cropped frames")
	}
	var text []string
	for _, b := range d.blocks[i] {
		text = append(text, b.Text)
	}
	return strings.Join(text, " "), d.blocks[i], nil
}

func (d *hudTextDriver) KeyTap(context.Context, string) error       { d.inputs++; return nil }
func (d *hudTextDriver) KeyHold(context.Context, string, int) error { d.inputs++; return nil }
func (d *hudTextDriver) MouseMove(context.Context, int, int) error  { d.inputs++; return nil }

func hudTextRecipe() *recipe.Recipe {
	r := FlightRecipe()
	r.Stages = r.Stages[:1]
	r.Stages[0].Until = &recipe.Condition{ROI: "screen", Contains: "Interact"}
	r.Choices = nil
	r.Perception.ROIs = map[string]recipe.ROI{"screen": {Type: "screen_text", Rect: [4]float64{0, 0, 1, 1}}}
	r.Navigation.Steering = recipe.SteeringGround
	r.Navigation.HUDMarker = &recipe.HUDMarker{Marker: "screen", MarkerText: "Guide"}
	r.Escalation = &recipe.Escalation{NoChangeRepeats: 3, StopOnly: true}
	return r
}

func TestHUDTextPipelineUsesFreshBoxAndStopsWithoutInputOnLossOrDuplicates(t *testing.T) {
	d := &hudTextDriver{Driver: sim.New(nil, 1)}
	for _, x := range []int{40, 560, -1, 40} {
		d.frames = append(d.frames, image.NewRGBA(image.Rect(0, 0, 640, 360)))
		var blocks []bridge.TextBlock
		if x >= 0 {
			blocks = append(blocks, bridge.TextBlock{Text: "Guide", X: x, Y: 150, W: 40, H: 20})
		}
		d.blocks = append(d.blocks, blocks)
	}
	d.blocks[3] = append(d.blocks[3], bridge.TextBlock{Text: "Guide", X: 500, Y: 150, W: 40, H: 20})
	r := hudTextRecipe()
	e := &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(r.Navigation)}
	e.nav, _ = newNavLoop(r)
	e.names = sortedROINames(r)
	for i := range d.frames {
		obs, err := e.perceive(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		_, problem, err := e.observeNavigation(context.Background(), obs, time.Unix(int64(i+1), 0))
		cmd, ok := e.nav.command(nil, false)
		if i < 2 {
			want := []string{"turn_left", "turn_right"}[i]
			if err != nil || problem != "" || !ok || cmd.Choice.ID != want || e.nav.arrived() {
				t.Fatalf("frame%d command=%+v error=%v %s", i, cmd, err, problem)
			}
		} else if err == nil || ok || e.nav.observed || e.nav.lastKnown || e.nav.view.Status.BearingKnown {
			t.Fatalf("lost/duplicate text reused target: frame%d command=%+v known=%t error=%v", i, cmd, e.nav.lastKnown, err)
		}
		if d.captures != i+1 || d.inputs != 0 {
			t.Fatal("extra capture or unexpected input")
		}
	}
}

func TestHUDTextRunMissingDuplicateAndActualArrivalSendNoInput(t *testing.T) {
	for _, mode := range []string{"missing", "duplicate", "arrived", "hazard"} {
		r := hudTextRecipe()
		blocks := []bridge.TextBlock{{Text: "Guide", X: 40, Y: 150, W: 40, H: 20}}
		switch mode {
		case "missing":
			blocks = nil
		case "duplicate":
			blocks = append(blocks, blocks[0])
		case "arrived":
			blocks = []bridge.TextBlock{{Text: "Interact", X: 500, Y: 160, W: 60, H: 20}}
		case "hazard":
			blocks = []bridge.TextBlock{{Text: "Interact VERIFY", X: 500, Y: 160, W: 120, H: 20}}
			r.Escalation.Anomalies = []recipe.Anomaly{{ID: "verify", When: recipe.Condition{ROI: "screen", Contains: "VERIFY"}, NeedsUser: true}}
		}
		d := &hudTextDriver{Driver: sim.New(nil, 1), frames: []image.Image{image.NewRGBA(image.Rect(0, 0, 640, 360))}, blocks: [][]bridge.TextBlock{blocks}}
		res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 1}).Run(context.Background())
		if d.inputs != 0 || res.Completed != (mode == "arrived") || (err == nil) != (mode == "arrived") {
			t.Fatalf("%s result=%+v error=%v inputs=%d", mode, res, err, d.inputs)
		}
	}
}

func TestHUDTextBoxGrowthDoesNotBypassThreeUnchangedStop(t *testing.T) {
	r := hudTextRecipe()
	d := &hudTextDriver{Driver: sim.New(nil, 1)}
	for _, width := range []int{40, 60, 80, 100} {
		d.frames = append(d.frames, image.NewRGBA(image.Rect(0, 0, 640, 360)))
		d.blocks = append(d.blocks, []bridge.TextBlock{{Text: "Guide", X: 320 - width/2, Y: 150, W: width, H: 20}})
	}
	e := &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(r.Navigation)}
	e.nav, _ = newNavLoop(r)
	e.names = sortedROINames(r)
	e.resetEscalation()
	for i := range d.frames {
		obs, err := e.perceive(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		state, problem, err := e.observeNavigation(context.Background(), obs, time.Unix(int64(i+1), 0))
		if err != nil || problem != "" {
			t.Fatalf("observation %d: %s %v", i, problem, err)
		}
		problem, _ = e.detectProblem(state, obs.readings, time.Unix(int64(i+1), 0), 0, nil)
		if i == 3 {
			if !strings.Contains(problem, "no observable change after 3") {
				t.Fatalf("box growth fabricated progress: %q", problem)
			}
		} else if problem != "" {
			t.Fatalf("stopped early: %s", problem)
		}
		e.noteExecuted(recipe.Choice{ID: "move_forward_probe", Moves: true}, true)
	}
	if d.inputs != 0 {
		t.Fatal("offline navigation evaluation sent input")
	}
}

func TestHUDTextStageSwitchClearsOldGoalAndDistance(t *testing.T) {
	r := hudTextRecipe()
	r.Perception.ROIs["beacon"] = recipe.ROI{Type: "color", Rect: [4]float64{0, 0, 1, 1}, Color: "#ff00ff"}
	r.Perception.ROIs["distance"] = recipe.ROI{Type: "ocr_number", Rect: [4]float64{0, 0, .1, .1}}
	r.Navigation.HUDMarker = &recipe.HUDMarker{Marker: "beacon", Distance: "distance"}
	r.Stages = []recipe.Stage{
		{ID: "beacon_one", Navigate: &recipe.NavigateGoal{Target: recipe.TargetHUDMarker}},
		{ID: "label", Navigate: &recipe.NavigateGoal{Target: recipe.TargetHUDMarker, POI: "screen", Text: "Guide"}, Until: &recipe.Condition{ROI: "screen", Contains: "Interact"}},
		{ID: "beacon_two", Navigate: &recipe.NavigateGoal{Target: recipe.TargetHUDMarker}},
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Recipe: r, Blackboard: blackboard.New(r.Navigation)}
	e.nav, _ = newNavLoop(r)
	obs := observation{img: image.NewRGBA(image.Rect(0, 0, 640, 360)), readings: map[string]string{"distance": "100"}, blocks: map[string][]bridge.TextBlock{
		"screen": {{Text: "Guide", X: 40, Y: 150, W: 40, H: 20}},
		"beacon": {{Text: "beacon", X: 560, Y: 150, W: 40, H: 20}},
	}}
	for i, want := range []string{"turn_right", "turn_left", "turn_right"} {
		e.stageIndex = i
		_, problem, err := e.observeNavigation(context.Background(), obs, time.Unix(int64(i+1), 0))
		cmd, ok := e.nav.command(nil, false)
		if err != nil || problem != "" || !ok || cmd.Choice.ID != want || e.nav.view.DistanceKnown != (i != 1) || e.nav.lastCmd != nil || e.nav.speed != 0 {
			t.Fatalf("stage%d reused prior target: command=%+v view=%+v speed=%v error=%v/%s", i, cmd, e.nav.view, e.nav.speed, err, problem)
		}
		// Deliberately seed old calibration inputs; the next leg must drop them.
		e.nav.lastCmd, e.nav.speed = &nav.Command{WalkMS: 500, YawPx: 100, Synthesized: true}, 2
	}
}

func TestHUDTextOverrideKeepsArrivalDependencyChecksOnCurrentMarker(t *testing.T) {
	for _, mode := range []string{"arrived", "dependent", "hazard"} {
		r := arrivalFrameRecipe()
		r.Perception.ROIs["default_marker"] = recipe.ROI{Type: "color", Rect: [4]float64{0, 0, 1, 1}, Color: "#00ff00"}
		r.Navigation.HUDMarker.Marker = "default_marker"
		r.Stages[0].Navigate.POI = "nav_marker"
		d := &arrivalFrameDriver{Driver: sim.New(nil, 1), frame: componentFrame(image.Rect(40, 150, 60, 180), image.Rect(560, 150, 580, 180)), text: "DOCK"}
		if mode == "dependent" {
			r.Stages[0].Until = &recipe.Condition{ROI: "nav_marker", Empty: true}
		} else if mode == "hazard" {
			d.text = "DOCK VERIFY"
		}
		if (&Engine{Recipe: r}).independentHUDMarker("nav_marker") != (mode != "dependent") || (&Engine{Recipe: r}).independentHUDMarker("default_marker") {
			t.Fatal("arrival dependencies used global marker instead of current override")
		}
		res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 1}).Run(context.Background())
		if len(d.keys) != 0 || res.Completed != (mode == "arrived") || (err == nil) != (mode == "arrived") {
			t.Fatalf("%s result=%+v error=%v inputs=%v", mode, res, err, d.keys)
		}
	}
}
