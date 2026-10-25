package loop

import (
	"image"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// menuProgressObservation shares UI no-progress evidence with ordinary menu
// macros (including waits). Navigation retains its own movement/distance
// signals. Other ROIs remain exact, so changed material/resource counts, stage
// cues, and numerical combat observations are never discarded as OCR noise.
func (e *Engine) menuProgressObservation(readings map[string]string) (uiScreen, string, bool) {
	if e.stageIndex < len(e.Recipe.Stages) && e.Recipe.Stages[e.stageIndex].Navigate != nil {
		return nil, "", false
	}
	if len(e.Recipe.Stages) == 0 && len(e.Recipe.Navigation.Waypoints) > 0 {
		return nil, "", false
	}
	other := make(map[string]string, len(readings))
	var blocks []bridge.TextBlock
	found := false
	for name, text := range readings {
		if name == recipe.UIFocusReading && e.ui.stage == e.stageIndex && e.ui.focus != nil {
			other[name] = e.ui.focus.progress
			continue
		}
		roi := e.Recipe.Perception.ROIs[name]
		if roi.Type == "screen_text" && roiInStage(roi, e.Recipe.Stages, e.stageIndex) {
			found = true
			if e.Blackboard != nil {
				blocks = append(blocks, e.Blackboard.Blocks(name)...)
			}
			continue
		}
		other[name] = text
	}
	if !found {
		return nil, "", false
	}
	var size image.Point
	if e.Runner != nil {
		size = e.Runner.FrameSize
	}
	return stableUIScreen(blocks, size), e.observationHash(other), true
}
