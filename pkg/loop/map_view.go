package loop

import (
	"context"
	"fmt"
	"image"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

const defaultMapTimeout = 5 * time.Second

type mapObservation struct {
	nav.Frame
	png              []byte
	capturedAt       time.Time
	trackingDeadline time.Time
	frozenImage      *image.RGBA
	templateProofs   map[string]mapTemplateProof
}

// observeMap opens the game's full map with the recipe's macro, waits for
// the observed completion, recognizes the player marker and the leg's POI on
// that frame, and closes the map again. Interrupt checks are suspended: the
// map hides the world cues reflexes and stage conditions read.
func (e *Engine) observeMap(ctx context.Context, goal *recipe.NavigateGoal) (mapObservation, string, error) {
	m := e.Recipe.Navigation.Map
	timeout := time.Duration(m.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = defaultMapTimeout
	}
	e.inInterrupt = true
	defer func() { e.inInterrupt = false }()
	if err := e.Runner.Execute(ctx, recipe.Choice{ID: "map_open", Steps: m.Open}); err != nil {
		return mapObservation{}, "", err
	}
	opened, err := e.waitCondition(ctx, m.Opened, true, timeout)
	if err != nil {
		return mapObservation{}, "", err
	}
	if !opened {
		return mapObservation{}, fmt.Sprintf("the map did not open within %dms", timeout.Milliseconds()), nil
	}
	img, png, err := e.Driver.Screencap(ctx)
	if err != nil {
		return mapObservation{}, "", err
	}
	capturedAt := time.Now()
	if err := e.checkScreenFrame(ctx, img, png, nil, nil); err != nil {
		return mapObservation{}, "", err
	}
	e.Runner.FrameSize = img.Bounds().Size()
	frame := mapObservation{Frame: nav.Frame{Image: img, Readings: map[string]string{}, Blocks: map[string][]bridge.TextBlock{}}, png: png, capturedAt: capturedAt}
	if e.Bus != nil {
		// Freeze before closing the map: another capture may reuse the
		// driver's image or encoded buffer.
		if err := frame.freezePNG(); err != nil {
			return frame, "", err
		}
	}
	for _, name := range []string{m.Player, goal.POI} {
		text, blocks, err := e.recognizeMapROI(ctx, &frame, img, name)
		if err != nil {
			return frame, "", err
		}
		frame.Readings[name], frame.Blocks[name] = text, blocks
	}
	// OCR may require metadata on the driver's original image. Once its
	// readings are complete, freeze the pixels before closing the map: the
	// close-condition capture can otherwise replace the view cone with world
	// pixels before observeMapFrame reads it.
	frame.freezeImage()
	trackingProblem, err := e.trackMapTarget(ctx, &frame, goal, capturedAt)
	if err != nil {
		return frame, "", err
	}
	if err := e.Runner.Execute(ctx, recipe.Choice{ID: "map_close", Steps: m.Close}); err != nil {
		return frame, "", err
	}
	closed, want := m.Closed, true
	if closed == nil {
		closed, want = &m.Opened, false
	}
	ok, err := e.waitCondition(ctx, *closed, want, timeout)
	if err != nil {
		return frame, "", err
	}
	if !ok {
		return frame, fmt.Sprintf("the map did not close within %dms", timeout.Milliseconds()), nil
	}
	if !frame.trackingDeadline.IsZero() && time.Now().After(frame.trackingDeadline) {
		delete(frame.Blocks, goal.POI)
		frame.Readings[goal.POI] += " expired before map closed"
		return frame, "target occlusion tracking expired before the map closed", nil
	}
	return frame, trackingProblem, nil
}

// waitCondition polls fresh frames until the condition's match equals want.
// Offline runs look once: simulated actions take effect immediately.
func (e *Engine) waitCondition(ctx context.Context, c recipe.Condition, want bool, timeout time.Duration) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if e.conditionWait.evaluate == nil {
		return false, fmt.Errorf("map wait needs a condition observer")
	}
	progress := e.conditionWait.start()
	deadline := time.Now().Add(timeout)
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		matched, err := e.conditionWait.evaluate(ctx, c, want, progress)
		if err != nil {
			return false, err
		}
		if err := ctx.Err(); err != nil {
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
