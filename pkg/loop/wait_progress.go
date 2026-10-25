package loop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math/big"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// ErrConditionNoProgress is a terminal observation failure, not a timeout that
// can skip the remaining macro or request paid recovery.
var ErrConditionNoProgress = errors.New("condition wait made no observable progress")

type waitProgress struct {
	active, usesScreen bool
	samples            int
	screen             uiScreen
	other              string
	lastOther          map[string]string
}

func (p *waitProgress) begin() { *p = waitProgress{active: true} }

// observeWaitProgress counts only completed captures from EvaluateCondition.
// BeforeStep/DuringStep safety captures never count the same wait sample twice.
// The first failed observation is sample one; a third unchanged observation
// stops immediately. This local clock never changes the stage deadline.
func (e *Engine) observeWaitProgress(ctx context.Context, p *waitProgress, condition recipe.Condition, img image.Image, png []byte, readings map[string]string, blocks map[string][]bridge.TextBlock) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !p.active || e.screenPolicy().NoChangeRepeats <= 0 {
		return nil
	}
	for _, name := range condition.ROIs() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, seen := readings[name]; seen || name == recipe.StuckReading {
			continue
		}
		roi, ok := e.Recipe.Perception.ROIs[name]
		if !ok || e.mapOnly[name] || roi.Type == "motion" || roi.MinIncrease != 0 || !roiInStage(roi, e.Recipe.Stages, e.stageIndex) {
			readings[name] = ""
			continue
		}
		text, found, err := e.recognizeROI(ctx, img, name, roi, e.templates)
		if err != nil {
			return err
		}
		readings[name], blocks[name] = text, found
	}
	// Full-frame page text is useful even when this wait concerns only a
	// numeric/role signal. Reuse the same capture and already-read safety ROIs.
	for _, name := range sortedROINames(e.Recipe) {
		if err := ctx.Err(); err != nil {
			return err
		}
		roi := e.Recipe.Perception.ROIs[name]
		if roi.Type != "screen_text" || e.mapOnly[name] || !roiInStage(roi, e.Recipe.Stages, e.stageIndex) {
			continue
		}
		if _, seen := readings[name]; seen {
			continue
		}
		text, found, err := e.recognizeROI(ctx, img, name, roi, e.templates)
		if err != nil {
			return err
		}
		readings[name], blocks[name] = text, found
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	other := map[string]string{}
	for _, name := range condition.ROIs() {
		roi := e.Recipe.Perception.ROIs[name]
		typ := roi.Type
		if typ == "screen_text" || typ == "motion" || roi.MinIncrease != 0 {
			continue
		}
		value := strings.TrimSpace(readings[name])
		if typ == "ocr_number" || typ == "color_fraction" || typ == "color_rank" {
			if _, err := recipe.CaptureNumbers([]string{name}, readings, 0); err != nil {
				value = ""
			} else if number, ok := new(big.Rat).SetString(value); ok {
				value = number.RatString()
			}
		}
		if value == "" {
			// Losing a signal is not observed progress. Retain only its last
			// comparison baseline; never feed it back to the until predicate.
			value = p.lastOther[name]
		}
		other[name] = value
	}
	var textBlocks []bridge.TextBlock
	usesScreen := false
	for name := range readings {
		if e.Recipe.Perception.ROIs[name].Type != "screen_text" {
			continue
		}
		usesScreen = true
		for _, b := range blocks[name] {
			// Background counters cannot keep a waiting page alive. Numeric
			// progress belongs to explicitly referenced numeric ROI readings;
			// the actual until predicate was already checked before this hook.
			_, letters, _ := uiTextParts(b.Text)
			if letters != "" {
				b.Text = letters
				textBlocks = append(textBlocks, b)
			}
		}
	}
	next, hash := stableUIScreen(textBlocks, img.Bounds().Size()), e.observationHash(other)
	p.lastOther = other
	unchanged := p.samples > 0 && p.usesScreen == usesScreen && p.other == hash
	if usesScreen {
		unchanged = unchanged && sameUIScreen(p.screen, next)
	}
	if !unchanged {
		p.samples, p.screen, p.other, p.usesScreen = 1, next, hash, usesScreen
	} else {
		p.samples++
	}
	if p.samples < e.screenPolicy().NoChangeRepeats {
		return nil
	}
	err := fmt.Errorf("%w after %d unchanged observations", ErrConditionNoProgress, p.samples)
	state := e.Blackboard.Snapshot()
	state.ROIReadings = make(map[string]string, len(readings))
	state.TextBlocks = nil
	for name, value := range readings {
		state.ROIReadings[name] = value
		state.TextBlocks = append(state.TextBlocks, blocks[name]...)
	}
	e.emit("log", "wait stopped without progress: "+err.Error(), &state, nil, append([]byte(nil), png...))
	return err
}
