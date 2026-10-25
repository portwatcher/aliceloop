package loop

import (
	"context"
	"fmt"
	"image"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// locateFreshText authorizes one tap from one new frame. Cached boxes from a
// successful wait or a previous page never authorize another input. Only the
// requested text ROI(s) and safety signals are read, so unrelated navigation
// detections cannot block a text-only cleanup page.
func (e *Engine) locateFreshText(ctx context.Context, text, roiName string) (bridge.TextBlock, error) {
	return e.locateRequiredText(ctx, text, roiName, nil)
}

func (e *Engine) locateRequiredText(ctx context.Context, text, roiName string, require *recipe.Condition) (bridge.TextBlock, error) {
	return e.locateStepText(ctx, recipe.Step{Action: "tap_text", Text: text, ROI: roiName, Require: require})
}

func (e *Engine) locateStepText(ctx context.Context, step recipe.Step) (bridge.TextBlock, error) {
	text, roiName, require := step.Text, step.ROI, step.Require
	if step.TextRelation != nil {
		if err := step.Validate(); err != nil {
			return bridge.TextBlock{}, err
		}
		roi, ok := e.Recipe.Perception.ROIs[roiName]
		if !ok || roi.Type != "screen_text" || roi.Rect != [4]float64{0, 0, 1, 1} {
			return bridge.TextBlock{}, fmt.Errorf("text_relation needs a full-frame screen_text ROI")
		}
	}
	names := sortedROINames(e.Recipe)
	if roiName != "" {
		names = []string{roiName}
	}
	var selected []string
	for _, name := range names {
		roi, ok := e.Recipe.Perception.ROIs[name]
		active := ok && !e.mapOnly[name] && roiInStage(roi, e.Recipe.Stages, e.stageIndex)
		textual := roi.Type == "screen_text" || roi.Type == "ocr_text" || roi.Type == "ocr_number" || roi.Type == "ocr_coords"
		if !active || !textual {
			if roiName != "" {
				return bridge.TextBlock{}, fmt.Errorf("tap_text ROI %q is not an active text ROI", name)
			}
			continue
		}
		selected = append(selected, name)
	}
	if len(selected) == 0 {
		return bridge.TextBlock{}, fmt.Errorf("tap_text needs an active text ROI")
	}
	img, png, err := e.Driver.Screencap(ctx)
	if err != nil {
		return bridge.TextBlock{}, err
	}
	if e.Runner != nil {
		e.Runner.FrameSize = img.Bounds().Size()
	}
	readings, blocks := map[string]string{}, map[string][]bridge.TextBlock{}
	if err := e.checkScreenFrame(ctx, img, png, readings, blocks); err != nil {
		return bridge.TextBlock{}, err
	}
	if require != nil {
		matched, err := e.evaluateInputGuard(ctx, img, *require, readings, blocks)
		if err == nil && !matched {
			err = fmt.Errorf("tap_text require is false on the current frame")
		}
		if err != nil {
			e.emitInputGuard("tap_text authorization stopped: "+err.Error(), readings, png)
			return bridge.TextBlock{}, err
		}
	}
	var candidates []bridge.TextBlock
	for _, name := range selected {
		if _, seen := blocks[name]; !seen {
			value, found, err := e.recognizeROI(ctx, img, name, e.Recipe.Perception.ROIs[name], e.templates)
			if err != nil {
				return bridge.TextBlock{}, err
			}
			readings[name], blocks[name] = value, found
		}
		candidates = append(candidates, blocks[name]...)
	}
	e.Blackboard.SetBlocks(blocks)
	if err := ctx.Err(); err != nil {
		return bridge.TextBlock{}, err
	}
	if step.TextRelation != nil {
		found, err := textBelowAnchor(text, step.TextRelation.Below, candidates, img.Bounds())
		if err != nil {
			e.emitInputGuard("tap_text relation stopped: "+err.Error(), readings, png)
		}
		return found, err
	}
	return uniqueTextBlock(text, candidates, img.Bounds())
}

func uniqueTextBlock(text string, blocks []bridge.TextBlock, bounds image.Rectangle) (bridge.TextBlock, error) {
	needle := strings.ToLower(strings.TrimSpace(text))
	var found bridge.TextBlock
	count := 0
	seen := map[bridge.TextBlock]bool{}
	for _, b := range blocks {
		if needle == "" || !strings.Contains(strings.ToLower(strings.TrimSpace(b.Text)), needle) {
			continue
		}
		if b.W <= 0 || b.H <= 0 || b.X < bounds.Min.X || b.Y < bounds.Min.Y || b.X > bounds.Max.X || b.Y > bounds.Max.Y || b.W > bounds.Max.X-b.X || b.H > bounds.Max.Y-b.Y {
			return bridge.TextBlock{}, fmt.Errorf("UI text %q has invalid captured bounds", text)
		}
		key := b
		key.Confidence = 0 // The same box may appear in overlapping text ROIs.
		if seen[key] {
			continue
		}
		seen[key] = true
		found, count = b, count+1
	}
	if count != 1 {
		return bridge.TextBlock{}, fmt.Errorf("UI text %q needs one current match, found %d", text, count)
	}
	return found, nil
}
