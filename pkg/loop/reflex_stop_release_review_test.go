package loop

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestTerminalReflexCleanupDeadlineReleasesHeldKeyAndKeepsErrors(t *testing.T) {
	for _, releaseFails := range []bool{false, true} {
		r := terminalRecipe()
		r.Choices[0].StopTimeoutMS = 20
		r.Choices[0].Steps = []recipe.Step{
			{Action: "key_down", Key: "LMB"},
			{Action: "wait", DurationMS: 1000, Timing: "exact"},
			{Action: "key_tap", Key: "F"},
		}
		e, base := terminalEngine(r, "low ready")
		d := &terminalHeldDriver{terminalDriver: base}
		if releaseFails {
			d.releaseErr = errors.New("cleanup release uncertain")
		}
		e.Driver, e.Realtime = d, true
		result, err := e.Run(context.Background())
		if !errors.Is(err, ErrReflexStopped) || !errors.Is(err, context.DeadlineExceeded) ||
			result.Completed || result.Reflexes != 0 || result.Recoveries != 0 ||
			!reflect.DeepEqual(d.keys, []string{"down", "up"}) || d.held || !d.closed {
			t.Fatalf("releaseFails=%v result=%+v err=%v keys=%v held=%v", releaseFails, result, err, d.keys, d.held)
		}
		if releaseFails && (!errors.Is(err, actuator.ErrInputRelease) || !errors.Is(err, d.releaseErr)) {
			t.Fatalf("cleanup lost release failure: %v", err)
		}
	}
}
