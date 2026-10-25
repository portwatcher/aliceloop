package loop

import (
	"context"
	"fmt"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

const defaultMapTimeout = 5 * time.Second

// observeMap opens the game's full map with the recipe's macro, waits for
// the observed completion, recognizes the player marker and the leg's POI on
// that frame, and closes the map again. Interrupt checks are suspended: the
// map hides the world cues reflexes and stage conditions read.
func (e *Engine) observeMap(ctx context.Context, goal *recipe.NavigateGoal) (nav.Frame, string, error) {
	m := e.Recipe.Navigation.Map
	timeout := time.Duration(m.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = defaultMapTimeout
	}
	e.inInterrupt = true
	defer func() { e.inInterrupt = false }()
	if err := e.Runner.Execute(ctx, recipe.Choice{ID: "map_open", Steps: m.Open}); err != nil {
		return nav.Frame{}, "", err
	}
	opened, err := e.waitCondition(ctx, m.Opened, true, timeout)
	if err != nil {
		return nav.Frame{}, "", err
	}
	if !opened {
		return nav.Frame{}, fmt.Sprintf("the map did not open within %dms", timeout.Milliseconds()), nil
	}
	img, _, err := e.Driver.Screencap(ctx)
	if err != nil {
		return nav.Frame{}, "", err
	}
	e.Runner.FrameSize = img.Bounds().Size()
	frame := nav.Frame{Image: img, Readings: map[string]string{}, Blocks: map[string][]bridge.TextBlock{}}
	for _, name := range []string{m.Player, goal.POI} {
		text, blocks, err := e.recognizeROI(ctx, img, name, e.Recipe.Perception.ROIs[name], e.templates)
		if err != nil {
			return nav.Frame{}, "", err
		}
		frame.Readings[name], frame.Blocks[name] = text, blocks
	}
	if err := e.Runner.Execute(ctx, recipe.Choice{ID: "map_close", Steps: m.Close}); err != nil {
		return nav.Frame{}, "", err
	}
	closed, want := m.Closed, true
	if closed == nil {
		closed, want = &m.Opened, false
	}
	ok, err := e.waitCondition(ctx, *closed, want, timeout)
	if err != nil {
		return nav.Frame{}, "", err
	}
	if !ok {
		return nav.Frame{}, fmt.Sprintf("the map did not close within %dms", timeout.Milliseconds()), nil
	}
	return frame, "", nil
}

// waitCondition polls fresh frames until the condition's match equals want.
// Offline runs look once: simulated actions take effect immediately.
func (e *Engine) waitCondition(ctx context.Context, c recipe.Condition, want bool, timeout time.Duration) (bool, error) {
	deadline := time.Now().Add(timeout)
	for {
		matched, err := e.Runner.EvaluateCondition(ctx, c)
		if err != nil {
			return false, err
		}
		if matched == want {
			return true, nil
		}
		if !e.Realtime || time.Now().After(deadline) {
			return false, nil
		}
		if err := bridge.Wait(ctx, 100*time.Millisecond); err != nil {
			return false, err
		}
	}
}

func mapFixMessage(v nav.View) string {
	heading := "heading unknown"
	if v.HeadingKnown {
		heading = fmt.Sprintf("heading %.0f°, error %.0f°", v.Heading, v.AngleError)
	}
	return fmt.Sprintf("map fix: %s at %.0f px, %s", v.Status.TargetID, v.Distance, heading)
}
