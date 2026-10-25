package loop

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func (e *Engine) uiSelectorAction(ctx context.Context, state blackboard.WorldState, g recipe.UIGoal, roi string, frame []byte) (*action, string, error) {
	img, err := png.Decode(bytes.NewReader(frame))
	if err != nil {
		return nil, "", fmt.Errorf("UI selector needs the current captured frame: %w", err)
	}
	controls, err := ocr.ClosedSquares(ctx, img)
	if err != nil {
		return nil, "", err
	}
	var blocks []bridge.TextBlock
	allBlocks := e.Blackboard.Blocks(roi)
	for _, b := range allBlocks {
		if !avoided(b.Text, g.Avoid) {
			blocks = append(blocks, b)
		}
	}
	var b bridge.TextBlock
	if g.Selector.Shape == "circle" {
		circles, detectErr := ocr.ClosedCircles(ctx, img)
		if detectErr != nil {
			return nil, "", detectErr
		}
		if g.Selector.Order == "rightmost" {
			b, err = nav.TextRightmostControl(blocks, circles, controls, *g.Selector)
		} else {
			b, err = nav.TextControlRow(blocks, circles, controls, *g.Selector, state.ROIReadings[g.Selector.IndexROI])
		}
		controls = circles
	} else {
		b, err = nav.TextAdjacentControl(blocks, controls, *g.Selector)
	}
	if err != nil {
		return nil, "UI selector: " + err.Error(), nil
	}
	selected := image.Rect(b.X, b.Y, b.X+b.W, b.Y+b.H)
	for _, text := range allBlocks {
		if avoided(text.Text, g.Avoid) && !selected.Intersect(image.Rect(text.X, text.Y, text.X+text.W, text.Y+text.H)).Empty() {
			return nil, fmt.Sprintf("UI selector: selected control contains avoided text %q", text.Text), nil
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	e.emit("ui_control", fmt.Sprintf("observed %s at %d,%d from %d closed controls", b.Text, b.X+b.W/2, b.Y+b.H/2, len(controls)), nil, nil, frame)
	return uiTap(uiCandidate{block: b}, 1, "text-associated closed control"), "", nil
}
