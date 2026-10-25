package loop

import (
	"context"
	"fmt"
	"image"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func (e *Engine) evaluateInputGuard(ctx context.Context, img image.Image, c recipe.Condition, readings map[string]string, blocks map[string][]bridge.TextBlock) (bool, error) {
	if err := c.ValidateInputGuard(e.Recipe.Perception.ROIs); err != nil {
		return false, err
	}
	for _, name := range c.ROIs() {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		roi := e.Recipe.Perception.ROIs[name]
		if e.mapOnly[name] || !roiInStage(roi, e.Recipe.Stages, e.stageIndex) {
			return false, fmt.Errorf("input guard ROI %s is not active", name)
		}
		if _, seen := readings[name]; seen {
			continue
		}
		text, found, err := e.recognizeROI(ctx, img, name, roi, e.templates)
		if err != nil {
			return false, err
		}
		readings[name], blocks[name] = text, found
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return c.EvaluateInputGuard(readings, e.Recipe.Perception.ROIs)
}

func (e *Engine) chooseCase(ctx context.Context, cases []recipe.StepCase) (index int, err error) {
	if err := (recipe.Step{Action: "choose", Cases: cases}).Validate(); err != nil {
		return -1, err
	}
	img, png, err := e.Driver.Screencap(ctx)
	if err != nil {
		return -1, err
	}
	if e.Runner != nil {
		e.Runner.FrameSize = img.Bounds().Size()
	}
	readings, blocks := map[string]string{}, map[string][]bridge.TextBlock{}
	if err := e.checkScreenFrame(ctx, img, png, readings, blocks); err != nil {
		return -1, err
	}
	defer func() {
		e.Blackboard.SetBlocks(blocks)
		if err != nil {
			e.emitInputGuard("choose stopped: "+err.Error(), readings, png)
		} else {
			e.emitInputGuard(fmt.Sprintf("choose selected case %d of %d", index+1, len(cases)), readings, png)
		}
	}()
	index = -1
	for i, c := range cases {
		matched, readErr := e.evaluateInputGuard(ctx, img, c.When, readings, blocks)
		if readErr != nil {
			return -1, readErr
		}
		if !matched {
			continue
		}
		if index != -1 {
			return -1, fmt.Errorf("choose is ambiguous: cases %d and %d match", index+1, i+1)
		}
		index = i
	}
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	if index == -1 {
		return -1, fmt.Errorf("choose has no matching current case")
	}
	return index, nil
}

func (e *Engine) emitInputGuard(message string, readings map[string]string, png []byte) {
	state := e.Blackboard.Snapshot()
	state.TextBlocks = nil // Previous tick geometry is not this guard's evidence.
	state.ROIReadings = make(map[string]string, len(readings))
	for key, value := range readings {
		state.ROIReadings[key] = value
	}
	e.emit("input_guard", message, &state, nil, append([]byte(nil), png...))
}
