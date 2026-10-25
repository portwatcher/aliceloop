package loop

import (
	"context"
	"fmt"
	"image"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func (e *Engine) configureInterrupts(templates map[string]image.Image) {
	if e.Runner.EvaluateCondition == nil {
		e.Runner.EvaluateCondition = func(ctx context.Context, condition recipe.Condition) (bool, error) {
			img, _, err := e.Driver.Screencap(ctx)
			if err != nil {
				return false, err
			}
			e.Runner.FrameSize = img.Bounds().Size()
			readings := map[string]string{}
			blocks := map[string][]bridge.TextBlock{}
			matched, err := matchLiveCondition(condition, readings, e.Blackboard.Snapshot().LastAction, func(name string) (string, error) {
				if text, ok := readings[name]; ok {
					return text, nil
				}
				if name == recipe.StuckReading {
					return e.Blackboard.Snapshot().ROIReadings[name], nil
				}
				roi := e.Recipe.Perception.ROIs[name]
				if !roiInStage(roi, e.Recipe.Stages, e.stageIndex) {
					return "", nil
				}
				text, boxes, err := e.recognizeROI(ctx, img, name, roi, templates)
				blocks[name] = boxes
				return text, err
			})
			e.Blackboard.SetBlocks(blocks)
			return matched, err
		}
	}
	var choices []recipe.Choice
	for _, c := range e.Recipe.Choices {
		if c.Reflex && c.When != nil {
			choices = append(choices, c)
		}
	}
	_, hasException := e.Recipe.Perception.ROIs["exception"]
	if (!hasException && len(choices) == 0 && len(e.Recipe.Stages) == 0) || e.Runner.BeforeStep != nil {
		return
	}
	check := func(ctx context.Context) error {
		if e.inInterrupt {
			return nil
		}
		if !hasException && len(choices) == 0 && (e.stageIndex >= len(e.Recipe.Stages) || e.Recipe.Stages[e.stageIndex].Until == nil) {
			return nil
		}
		img, _, err := e.Driver.Screencap(ctx)
		if err != nil {
			return err
		}
		if err := e.sampleMotion(img); err != nil {
			return err
		}
		readings := map[string]string{}
		read := func(name string) (string, error) {
			if text, ok := readings[name]; ok {
				return text, nil
			}
			if name == recipe.StuckReading {
				return e.Blackboard.Snapshot().ROIReadings[name], nil
			}
			roi := e.Recipe.Perception.ROIs[name]
			if !roiInStage(roi, e.Recipe.Stages, e.stageIndex) {
				readings[name] = ""
				return "", nil
			}
			text, _, err := e.recognizeROI(ctx, img, name, roi, templates)
			readings[name] = text
			return text, err
		}
		if hasException {
			text, err := read("exception")
			if err != nil {
				return err
			}
			if strings.TrimSpace(text) != "" {
				return fmt.Errorf("%w: %s", errMacroInterrupted, strings.TrimSpace(text))
			}
		}
		lastAction := e.Blackboard.Snapshot().LastAction
		if e.stageIndex < len(e.Recipe.Stages) && e.Recipe.Stages[e.stageIndex].Until != nil {
			matched, err := matchLiveCondition(*e.Recipe.Stages[e.stageIndex].Until, readings, lastAction, read)
			if err != nil {
				return err
			}
			if matched {
				return errStageSatisfied
			}
		}
		for _, c := range choices {
			if !e.choiceReady(c) {
				continue
			}
			if c.Stage != "" && (e.stageIndex >= len(e.Recipe.Stages) || c.Stage != e.Recipe.Stages[e.stageIndex].ID) {
				continue
			}
			matched, err := matchLiveCondition(*c.When, readings, lastAction, read)
			if err != nil {
				return err
			}
			if matched {
				e.pendingReflex = &c
				return errReflexTriggered
			}
		}
		return nil
	}
	e.Runner.BeforeStep = func(ctx context.Context, _ int, _ recipe.Step) error { return check(ctx) }
	e.Runner.DuringStep = check
}

// Evaluate lazily, keeping all guards on the same frame. Put cheap color guards
// first in the recipe so absent flashes do not incur an OCR round trip.
func matchLiveCondition(c recipe.Condition, readings map[string]string, lastAction string, read func(string) (string, error)) (bool, error) {
	local := c
	local.All, local.Any = nil, nil
	for _, name := range local.ROIs() {
		text, err := read(name)
		if err != nil {
			return false, err
		}
		readings[name] = text
	}
	if !local.Match(readings, lastAction) {
		return false, nil
	}
	for _, sub := range c.All {
		ok, err := matchLiveCondition(sub, readings, lastAction, read)
		if err != nil || !ok {
			return ok, err
		}
	}
	if len(c.Any) == 0 {
		return true, nil
	}
	for _, sub := range c.Any {
		ok, err := matchLiveCondition(sub, readings, lastAction, read)
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}
