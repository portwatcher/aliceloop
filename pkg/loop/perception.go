package loop

import (
	"math"
	"regexp"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func extractOCRText(text, pattern string) (string, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", err
	}
	matches := re.FindAllString(text, 2)
	if len(matches) != 1 {
		return "", nil
	}
	return matches[0], nil
}

func roiInStage(roi recipe.ROI, stages []recipe.Stage, index int) bool {
	if len(roi.Stages) == 0 {
		return true
	}
	if index >= len(stages) {
		return false
	}
	for _, stage := range roi.Stages {
		if stage == stages[index].ID {
			return true
		}
	}
	return false
}

// Keep text aligned with the label's left edge, within the ROI's vertical
// bounds. This associates a card's progress and button with its own title even
// when a carousel moves it. Neighboring cards must be farther apart than the
// configured fraction of frame width. Missing anchors produce no reading.
func anchoredColumn(blocks []bridge.TextBlock, anchor string, tolerance float64, width int) (string, []bridge.TextBlock) {
	var found *bridge.TextBlock
	for i := range blocks {
		if strings.Contains(strings.ToLower(blocks[i].Text), strings.ToLower(anchor)) && (found == nil || blocks[i].Confidence > found.Confidence) {
			found = &blocks[i]
		}
	}
	if found == nil {
		return "", nil
	}
	if tolerance == 0 {
		tolerance = .06
	}
	var selected []bridge.TextBlock
	var texts []string
	for _, block := range blocks {
		if math.Abs(float64(block.X-found.X)) <= tolerance*float64(width) {
			selected = append(selected, block)
			texts = append(texts, block.Text)
		}
	}
	return strings.Join(texts, " "), selected
}
