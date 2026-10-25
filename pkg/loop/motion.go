package loop

import (
	"context"
	"fmt"
	"image"
	"strconv"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// motionReading scores the view change inside a motion ROI since that ROI was
// last recognized. The first look has nothing to compare and reads empty.
func (e *Engine) motionReading(img image.Image, name string, roi recipe.ROI) (string, []bridge.TextBlock, error) {
	rect, err := bridge.PixelRect(img, roi.Rect)
	if err != nil {
		return "", nil, err
	}
	if e.motionFrames == nil {
		e.motionFrames = map[string]image.Image{}
	}
	prev := e.motionFrames[name]
	e.motionFrames[name] = img
	if prev == nil {
		return "", nil, nil
	}
	score, err := ocr.MotionScore(prev, img, rect)
	if err != nil {
		return "", nil, fmt.Errorf("ROI %s: %w", name, err)
	}
	return fmt.Sprintf("motion %.4f", score), nil, nil
}

func parseMotion(text string) (float64, bool) {
	fields := strings.Fields(text)
	if len(fields) != 2 || fields[0] != "motion" {
		return 0, false
	}
	v, err := strconv.ParseFloat(fields[1], 64)
	return v, err == nil
}

// observeMotion feeds coordinate-free stuck detection: stillness after a
// moving choice counts toward is_stuck; anything else resets it.
func (e *Engine) observeMotion(state blackboard.WorldState, readings map[string]string) blackboard.WorldState {
	nav := e.Recipe.Navigation
	if nav.MotionROI == "" {
		return state
	}
	score, ok := parseMotion(readings[nav.MotionROI])
	return e.Blackboard.ObserveMotion(e.lastMoves && ok, score < nav.MotionStuckThreshold)
}

// motionProbe captures a fresh frame for replay drift checks and returns the
// change since the previous probe or tick observation of the same ROI.
func (e *Engine) motionProbe(ctx context.Context, name string) (float64, bool, error) {
	roi, ok := e.Recipe.Perception.ROIs[name]
	if !ok || roi.Type != "motion" {
		return 0, false, fmt.Errorf("motion probe needs a motion ROI, got %q", name)
	}
	img, _, err := e.Driver.Screencap(ctx)
	if err != nil {
		return 0, false, err
	}
	text, _, err := e.motionReading(img, name, roi)
	if err != nil {
		return 0, false, err
	}
	score, ok := parseMotion(text)
	return score, ok, nil
}
