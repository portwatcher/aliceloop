package loop

import (
	"bytes"
	"fmt"
	"image/png"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
)

func (frame *mapObservation) freezePNG() error {
	if len(frame.png) != 0 {
		frame.png = append([]byte(nil), frame.png...)
		return nil
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, frame.Image); err != nil {
		return fmt.Errorf("encode observed map: %w", err)
	}
	frame.png = buf.Bytes()
	return nil
}

// emitMapObservation publishes exactly the map frame that supplied the fix,
// including failed recognition. It never takes a second screenshot or changes
// the live blackboard's world-view readings.
func (e *Engine) emitMapObservation(frame mapObservation, problem string) error {
	if e.Bus == nil {
		return nil
	}
	encoded := frame.png
	if len(encoded) == 0 {
		return fmt.Errorf("observed map has no frozen screenshot")
	}
	observed := blackboard.New(e.Recipe.Navigation)
	observed.Observe(frame.Readings, e.tickTime)
	observed.SetBlocks(frame.Blocks)
	state := observed.Snapshot()
	kind, message := "map_fix", mapFixMessage(e.nav.view)
	if problem == "" {
		state = observed.SetNavigation(e.nav.view)
	} else {
		// A previous valid position must not look like a successful fix on
		// this frame. Keep only the leg's diagnostic status on failure.
		status := e.nav.status(false)
		state.Navigation = &status
		kind, message = "map_fix_error", "map observation failed: "+problem
	}
	current := e.Blackboard.Snapshot()
	state.Tick, state.LastAction = current.Tick, current.LastAction
	e.emit(kind, message, &state, nil, encoded)
	return nil
}
