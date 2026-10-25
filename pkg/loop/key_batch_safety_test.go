package loop

import (
	"context"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type safetyBatchDriver struct {
	*screenDriver
	batches int
	unsafe  bool
}

func (d *safetyBatchDriver) TimedKeyTapBatch(context.Context, string, []int) error {
	d.batches++
	d.unsafe = true
	return nil
}

func TestKeyBatchFreshSafetyStopsBeforeAndAfterInput(t *testing.T) {
	for _, alreadyUnsafe := range []bool{false, true} {
		r := menuRecipe(safetyEscalation())
		d := &safetyBatchDriver{screenDriver: &screenDriver{Driver: sim.New(nil, 1)}, unsafe: alreadyUnsafe}
		d.status = func() string {
			if d.unsafe {
				return "verify"
			}
			return "menu"
		}
		e := &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(r.Navigation), Runner: &actuator.Runner{Driver: d}}
		e.resetEscalation()
		e.configureInterrupts(nil)
		err := e.Runner.Execute(context.Background(), recipe.Choice{ID: "finite", Steps: []recipe.Step{
			{Action: "key_tap", Key: "E"}, {Action: "wait", DurationMS: 300, Timing: "exact"}, {Action: "key_tap", Key: "E"}, {Action: "key_tap", Key: "F"},
		}})
		wantBatches := 1
		if alreadyUnsafe {
			wantBatches = 0
		}
		if err == nil || !strings.Contains(err.Error(), "anomaly verification") || d.batches != wantBatches || len(d.keys) != 0 {
			t.Fatalf("beforeUnsafe=%v batches=%d keys=%v err=%v", alreadyUnsafe, d.batches, d.keys, err)
		}
	}
}
