package loop

import (
	"context"
	"image"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Each wait owns its progress state and desired predicate result. Map close
// may wait for false; ordinary wait_until waits for true. Neither changes the
// condition itself or borrows another wait's counter.
type conditionWaitObserver struct {
	begin    func()
	evaluate func(context.Context, recipe.Condition, bool, *waitProgress) (bool, error)
}

func (o conditionWaitObserver) start() *waitProgress {
	p := &waitProgress{}
	p.begin()
	if o.begin != nil {
		o.begin()
	}
	return p
}

func (e *Engine) configureConditionObserver(templates map[string]image.Image) {
	o := conditionWaitObserver{begin: e.Runner.BeginConditionWait}
	if e.Runner.EvaluateCondition == nil {
		o.evaluate = func(ctx context.Context, condition recipe.Condition, want bool, progress *waitProgress) (bool, error) {
			if err := ctx.Err(); err != nil {
				return false, err
			}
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
			if err == nil {
				err = ctx.Err()
			}
			if err == nil && matched != want {
				err = e.observeWaitProgress(ctx, progress, condition, img, png, readings, blocks)
			}
			e.Blackboard.SetBlocks(blocks)
			return matched, err
		}
	} else {
		// An extension may capture or wait internally. Preserve its predicate
		// result, with the existing independent fresh safety/progress capture.
		evaluate := e.Runner.EvaluateCondition
		checkFrame := e.hasScreenChecks() || e.screenPolicy().NoChangeRepeats > 0
		o.evaluate = func(ctx context.Context, condition recipe.Condition, want bool, progress *waitProgress) (bool, error) {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			matched, err := evaluate(ctx, condition)
			if err != nil {
				return false, err
			}
			if err = ctx.Err(); err != nil || !checkFrame {
				return matched, err
			}
			img, png, err := e.Driver.Screencap(ctx)
			if err != nil {
				return false, err
			}
			readings, blocks := map[string]string{}, map[string][]bridge.TextBlock{}
			if err := e.checkScreenFrame(ctx, img, png, readings, blocks); err != nil {
				return false, err
			}
			if err = ctx.Err(); err != nil {
				return false, err
			}
			if matched != want {
				if err := e.observeWaitProgress(ctx, progress, condition, img, png, readings, blocks); err != nil {
					return false, err
				}
			}
			e.Blackboard.SetBlocks(blocks)
			return matched, nil
		}
	}
	progress := &waitProgress{}
	e.Runner.BeginConditionWait = func() { progress = o.start() }
	e.Runner.EvaluateCondition = func(ctx context.Context, condition recipe.Condition) (bool, error) {
		return o.evaluate(ctx, condition, true, progress)
	}
	e.conditionWait = o
}
