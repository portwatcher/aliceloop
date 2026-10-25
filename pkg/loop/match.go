package loop

import (
	"context"
	"fmt"
	"image"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func (e *Engine) recognizeMatches(ctx context.Context, img image.Image, name string, roi recipe.ROI, tmpl image.Image) (string, []bridge.TextBlock, error) {
	rect, err := bridge.PixelRect(img, roi.Rect)
	if err != nil {
		return "", nil, err
	}
	threshold := roi.Threshold
	if threshold == 0 {
		threshold = .9
	}
	matches, err := ocr.MatchTemplatesContext(ctx, img, e.scaledTemplate(name, tmpl, img.Bounds()), rect, threshold, roi.MaxMatches)
	if err != nil || len(matches) == 0 {
		return "", nil, err
	}
	blocks := make([]bridge.TextBlock, len(matches))
	for i, match := range matches {
		b := match.Box
		blocks[i] = bridge.TextBlock{Text: name, Confidence: match.Score, X: b.Min.X, Y: b.Min.Y, W: b.Dx(), H: b.Dy()}
	}
	return fmt.Sprintf("matches %d best %.3f", len(matches), matches[0].Score), blocks, nil
}

func (e *Engine) configureMatchLocator() {
	if e.Runner.LocateMatch == nil {
		e.Runner.LocateMatch = e.locateMatch
	}
}

// locateMatch never uses cached blackboard boxes. Targets and anchors must be
// visible together on a fresh capture immediately before the input; this also
// works for a map-only ROI between a map-open and map-close step.
func (e *Engine) locateMatch(ctx context.Context, step recipe.Step) (bridge.TextBlock, error) {
	img, png, err := e.Driver.Screencap(ctx)
	if err != nil {
		return bridge.TextBlock{}, err
	}
	if err := e.checkScreenFrame(ctx, img, png, nil, nil); err != nil {
		return bridge.TextBlock{}, err
	}
	e.Runner.FrameSize = img.Bounds().Size()
	read := func(name string, anchor bool) ([]bridge.TextBlock, error) {
		roi, ok := e.Recipe.Perception.ROIs[name]
		if !ok || !roiInStage(roi, e.Recipe.Stages, e.stageIndex) {
			return nil, fmt.Errorf("match ROI %q is unavailable in the current stage", name)
		}
		if roi.Type == "template" && (anchor || roi.MaxMatches < 2) {
			// Single-best matching does not prove uniqueness. Detect a second
			// occurrence even when the ordinary reading asks for only one.
			roi.MaxMatches = 2
		}
		_, blocks, err := e.recognizeROI(ctx, img, name, roi, e.templates)
		return blocks, err
	}
	candidates, err := read(step.ROI, false)
	if err != nil {
		return bridge.TextBlock{}, err
	}
	var selected bridge.TextBlock
	if step.NearestTo == "" {
		if len(candidates) != 1 {
			return bridge.TextBlock{}, fmt.Errorf("tap_match needs exactly one target without nearest_to; found %d", len(candidates))
		}
		selected = candidates[0]
	} else {
		anchors, err := read(step.NearestTo, true)
		if err != nil {
			return bridge.TextBlock{}, err
		}
		if step.AnchorText != "" {
			anchors = exactAnchorText(anchors, step.AnchorText)
		}
		if len(anchors) != 1 {
			return bridge.TextBlock{}, fmt.Errorf("tap_match needs exactly one anchor; found %d", len(anchors))
		}
		gap := step.DistanceGap
		if gap == 0 {
			gap = .1
		}
		selected, err = nav.NearestMatch(candidates, anchors[0], gap)
		if err != nil {
			return bridge.TextBlock{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return bridge.TextBlock{}, err
	}
	e.emit("match_target", fmt.Sprintf("selected %s at %d,%d from %d candidates", step.ROI, selected.X+selected.W/2, selected.Y+selected.H/2, len(candidates)), nil, nil, png)
	return selected, nil
}

func exactAnchorText(blocks []bridge.TextBlock, text string) []bridge.TextBlock {
	normalize := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), "")) }
	want := normalize(text)
	var matches []bridge.TextBlock
	for _, block := range blocks {
		if block.W > 0 && block.H > 0 && normalize(block.Text) == want {
			matches = append(matches, block)
		}
	}
	return matches
}
