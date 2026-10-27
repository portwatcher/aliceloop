package console

import (
	"context"
	"fmt"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

var _ bridge.TimedMacro = (*Driver)(nil)

// macroSlack is the time a macro run may take beyond its planned input.
const macroSlack = 2 * time.Second

// TimedMacro runs the sequence as one console run of exact-timed steps on
// the retained controller: key_hold for presses, wait for released-key gaps.
// The run's input window is the planned duration plus a slack; a macro that
// outlives it is cancelled and reported as failed, never replayed.
func (d *Driver) TimedMacro(ctx context.Context, steps []bridge.MacroStep) error {
	total, err := bridge.MacroDuration(steps)
	if err != nil {
		return err
	}
	out := make([]recipe.Step, 0, len(steps))
	for _, s := range steps {
		if s.WaitMS > 0 {
			out = append(out, recipe.Step{Action: "wait", DurationMS: s.WaitMS, Timing: "exact"})
			continue
		}
		ms := s.HoldMS
		if ms <= 0 {
			ms = bridge.MacroTapMS
		}
		step := recipe.Step{Action: "key_hold", Key: s.Key, DurationMS: ms, Timing: "exact"}
		if err := step.Validate(); err != nil {
			return err
		}
		out = append(out, step)
	}
	d.opMu.Lock()
	defer d.opMu.Unlock()
	d.mu.Lock()
	lifetime, connected := d.ctx, d.cancel != nil
	d.mu.Unlock()
	if !connected {
		return fmt.Errorf("console controller is not connected")
	}
	budget := time.Duration(total)*time.Millisecond + macroSlack
	ctx, cancel := context.WithTimeout(ctx, budget+15*time.Second)
	defer cancel()
	stop := context.AfterFunc(lifetime, cancel)
	defer stop()
	_, _, err = d.runSteps(ctx, out, budget)
	return err
}
