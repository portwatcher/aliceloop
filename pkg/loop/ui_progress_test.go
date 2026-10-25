package loop

import (
	"context"
	"encoding/json"
	"image"
	"os"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type alternatingUI struct{ calls int }

func (d *alternatingUI) Name() string { return "alternating offline fixture" }
func (d *alternatingUI) RankChoices(_ context.Context, _, _ string, choices []recipe.Choice) ([]decider.ScoredChoice, error) {
	i := d.calls % len(choices)
	d.calls++
	return []decider.ScoredChoice{{ChoiceID: choices[i].ID, Probability: 1}}, nil
}

// Captured OCR boxes from five attempts on one menu page. Account ID boxes
// were removed; all remaining text, confidence and geometry are unchanged.
// The third frame includes a changed inventory filter, not a page transition.
func TestUICapturedPageStopsAcrossLabelsAndOCRNoise(t *testing.T) {
	data, err := os.ReadFile("testdata/ui_same_page_ocr.json")
	if err != nil {
		t.Fatal(err)
	}
	var captured struct {
		Width, Height int
		Frames        []struct {
			Tap    string
			Blocks []bridge.TextBlock
		}
	}
	if err = json.Unmarshal(data, &captured); err != nil {
		t.Fatal(err)
	}
	if len(captured.Frames) != 5 {
		t.Fatalf("captured frames: %d", len(captured.Frames))
	}
	base := stableUIScreen(captured.Frames[0].Blocks, image.Pt(captured.Width, captured.Height))
	for i, frame := range captured.Frames[1:] {
		if !sameUIScreen(base, stableUIScreen(frame.Blocks, image.Pt(captured.Width, captured.Height))) {
			t.Fatalf("captured frame %d falsely appeared to change page", i+1)
		}
	}
	r := MenuChainRecipe()
	r.Stages[0].UI.Path = nil
	r.Stages[0].UI.ROI = "screen"
	r.Escalation = &recipe.Escalation{StopOnly: true, NoChangeRepeats: 3}
	d := &alternatingUI{}
	e := &Engine{Recipe: r, Blackboard: blackboard.New(r.Navigation), Runner: &actuator.Runner{FrameSize: image.Pt(captured.Width, captured.Height)}, Decider: d}
	for i, frame := range captured.Frames[:4] {
		e.Blackboard.SetBlocks(map[string][]bridge.TextBlock{"screen": frame.Blocks})
		e.esc.currentHash = string(rune('a' + i)) // unrelated OCR readings change every tick
		a, problem, err := e.uiAction(context.Background(), e.Blackboard.Snapshot(), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if i == 3 {
			if a != nil || !strings.Contains(problem, "3 UI actions on the same screen") || d.calls != 3 {
				t.Fatalf("did not stop before fourth choice: action=%v problem=%s calls=%d", a, problem, d.calls)
			}
			break
		}
		if a == nil || problem != "" {
			t.Fatalf("attempt %d: %v %s", i, a, problem)
		}
		e.noteUITap(frame.Tap) // differing clicked labels must share the counter
	}
}

func TestUIProgressResetsOnTransitionAndDistinctCounter(t *testing.T) {
	page := []bridge.TextBlock{
		{Text: "Recommended items", Confidence: .99, X: 20, Y: 20, W: 200, H: 24},
		{Text: "Source", Confidence: .99, X: 100, Y: 100, W: 90, H: 24},
		{Text: "Quantity", Confidence: .99, X: 100, Y: 150, W: 100, H: 24},
		{Text: "10", Confidence: .99, X: 250, Y: 150, W: 40, H: 24},
	}
	e := &Engine{Runner: &actuator.Runner{FrameSize: image.Pt(800, 600)}}
	e.observeUIProgress(page)
	e.noteUITap("Recommended items")
	e.noteUITap("Source")
	moved := append([]bridge.TextBlock(nil), page...)
	for i := range moved {
		moved[i].X += 3
		moved[i].Y -= 2
	}
	moved = append(moved, bridge.TextBlock{Text: "noisy", Confidence: .2, X: 120, Y: 5, W: 30, H: 4})
	e.observeUIProgress(moved)
	if e.ui.repeats != 2 {
		t.Fatal("minor OCR movement reset count")
	}
	// Loss of recognition is uncertainty, never evidence of progress.
	e.observeUIProgress(nil)
	if e.ui.repeats != 2 {
		t.Fatal("OCR dropout reset count")
	}
	quantity := append([]bridge.TextBlock(nil), page...)
	quantity[3].Text = "11"
	e.observeUIProgress(quantity)
	if e.ui.repeats != 0 {
		t.Fatal("distinct large quantity did not reset progress")
	}
	e.noteUITap("Quantity")
	next := []bridge.TextBlock{{Text: "Available destinations", Confidence: .99, X: 50, Y: 30, W: 240, H: 24}, {Text: "Travel", Confidence: .99, X: 600, Y: 500, W: 80, H: 24}}
	e.observeUIProgress(next)
	if e.ui.repeats != 0 {
		t.Fatal("new menu page retained old count")
	}
	e.noteUITap("Travel")
	if e.ui.repeats != 1 {
		t.Fatal("new page did not start fresh counter")
	}
}

func TestUISignatureScalesAndKeepsNumericDifferences(t *testing.T) {
	blocks := []bridge.TextBlock{{Text: "Open source", Confidence: .99, X: 100, Y: 200, W: 150, H: 24}, {Text: "97.4%", Confidence: .99, X: 500, Y: 200, W: 70, H: 24}}
	scaled := append([]bridge.TextBlock(nil), blocks...)
	for i := range scaled {
		scaled[i].X *= 2
		scaled[i].Y *= 2
		scaled[i].W *= 2
		scaled[i].H *= 2
	}
	before := stableUIScreen(blocks, image.Pt(800, 600))
	if !sameUIScreen(before, stableUIScreen(scaled, image.Pt(1600, 1200))) {
		t.Fatal("resolution scale changed signature")
	}
	scaled[1].Text = "98.4%"
	if sameUIScreen(before, stableUIScreen(scaled, image.Pt(1600, 1200))) {
		t.Fatal("high-confidence numeric progress ignored")
	}
}

func TestUICapturedMenuTransitionsResetCounter(t *testing.T) {
	data, err := os.ReadFile("testdata/ui_menu_transition_ocr.json")
	if err != nil {
		t.Fatal(err)
	}
	var captured struct {
		Width, Height int
		Frames        []struct{ Blocks []bridge.TextBlock }
	}
	if err = json.Unmarshal(data, &captured); err != nil {
		t.Fatal(err)
	}
	if len(captured.Frames) != 3 {
		t.Fatal("missing captured menu transitions")
	}
	e := &Engine{Runner: &actuator.Runner{FrameSize: image.Pt(captured.Width, captured.Height)}}
	for i, frame := range captured.Frames {
		e.observeUIProgress(frame.Blocks)
		if e.ui.repeats != 0 {
			t.Fatalf("captured transition %d was treated as unchanged", i)
		}
		e.noteUITap("next menu")
	}
}
