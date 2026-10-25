package loop

import (
	"context"
	"image"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func (e *Engine) configureInterrupts(templates map[string]image.Image) {
	progress := &waitProgress{}
	beginWait := e.Runner.BeginConditionWait
	e.Runner.BeginConditionWait = func() {
		progress.begin()
		if beginWait != nil {
			beginWait()
		}
	}
	if e.Runner.EvaluateCondition == nil {
		e.Runner.EvaluateCondition = func(ctx context.Context, condition recipe.Condition) (bool, error) {
			img, png, err := e.Driver.Screencap(ctx)
			if err != nil {
				return false, err
			}
			e.Runner.FrameSize = img.Bounds().Size()
			readings := map[string]string{}
			blocks := map[string][]bridge.TextBlock{}
			if err := e.checkScreenFrame(ctx, img, png, readings, blocks); err != nil {
				return false, err
			}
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
			if err == nil && !matched {
				err = e.observeWaitProgress(ctx, progress, condition, img, png, readings, blocks)
			}
			e.Blackboard.SetBlocks(blocks)
			return matched, err
		}
	} else if e.hasScreenChecks() || e.screenPolicy().NoChangeRepeats > 0 {
		// An extension may capture or wait internally. Check a new frame after
		// it returns, before a successful wait can authorize the next input.
		evaluate := e.Runner.EvaluateCondition
		e.Runner.EvaluateCondition = func(ctx context.Context, condition recipe.Condition) (bool, error) {
			matched, err := evaluate(ctx, condition)
			if err != nil {
				return false, err
			}
			img, png, err := e.Driver.Screencap(ctx)
			if err != nil {
				return false, err
			}
			readings, blocks := map[string]string{}, map[string][]bridge.TextBlock{}
			if err := e.checkScreenFrame(ctx, img, png, readings, blocks); err != nil {
				return false, err
			}
			if !matched {
				if err := e.observeWaitProgress(ctx, progress, condition, img, png, readings, blocks); err != nil {
					return false, err
				}
			}
			e.Blackboard.SetBlocks(blocks)
			return matched, nil
		}
	}
	var choices []recipe.Choice
	for _, c := range e.Recipe.Choices {
		if c.Reflex && c.When != nil {
			choices = append(choices, c)
		}
	}
	// A successful conditional wait only proves its own cue. A reflex may
	// have become eligible on that frame or before the following input.
	if len(choices) > 0 {
		e.Runner.CheckAfterWait = true
	}
	hasSafety := e.hasScreenChecks()
	if !hasSafety && len(choices) == 0 && len(e.Recipe.Stages) == 0 {
		return
	}
	check := func(ctx context.Context) error {
		if e.inInterrupt && !hasSafety {
			return nil
		}
		if !hasSafety && len(choices) == 0 && (e.stageIndex >= len(e.Recipe.Stages) || e.Recipe.Stages[e.stageIndex].Until == nil) {
			return nil
		}
		img, png, err := e.Driver.Screencap(ctx)
		if err != nil {
			return err
		}
		readings := map[string]string{}
		if err := e.checkScreenFrame(ctx, img, png, readings, nil); err != nil {
			return err
		}
		if e.inInterrupt {
			return nil
		}
		if err := e.sampleMotion(img); err != nil {
			return err
		}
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
	before, during := e.Runner.BeforeStep, e.Runner.DuringStep
	e.Runner.BeforeStep = func(ctx context.Context, index int, step recipe.Step) error {
		if err := check(ctx); err != nil {
			return err
		}
		if before != nil {
			return before(ctx, index, step)
		}
		return nil
	}
	e.Runner.DuringStep = func(ctx context.Context) error {
		if err := check(ctx); err != nil {
			return err
		}
		if during != nil {
			return during(ctx)
		}
		return nil
	}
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
