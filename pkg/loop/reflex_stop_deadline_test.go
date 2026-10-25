package loop

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type terminalHeldDriver struct {
	*terminalDriver
	releaseErr error
	onRelease  func()
	held       bool
}

func (d *terminalHeldDriver) KeyDown(ctx context.Context, _ string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.held = true
	d.keys = append(d.keys, "down")
	d.phase = "low ready"
	return nil
}
func (d *terminalHeldDriver) KeyUp(ctx context.Context, _ string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.held = false
	d.keys = append(d.keys, "up")
	if d.onRelease != nil {
		d.onRelease()
	}
	return d.releaseErr
}

func TestTerminalReflexReleaseGapKeepsSafetyAndParentCancellation(t *testing.T) {
	for _, mode := range []string{"stage deadline", "parent cancel", "release failure", "verification"} {
		t.Run(mode, func(t *testing.T) {
			r := terminalRecipe()
			r.Choices[1].Steps = []recipe.Step{{Action: "key_down", Key: "LMB"}, {Action: "wait_until", Until: &recipe.Condition{ROI: "status", Contains: "ready"}, TimeoutMS: 100}, keyTap("E")}
			e, base := terminalEngine(r, "ready")
			d := &terminalHeldDriver{terminalDriver: base}
			e.Driver = d
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			want := []string{"down", "up"}
			switch mode {
			case "stage deadline":
				r.Escalation.StageTimeoutMS = 100
				e.Realtime = true
				d.onRelease = func() { time.Sleep(150 * time.Millisecond) }
				want = append(want, "ESC", "ENTER", "EXIT")
			case "parent cancel":
				d.onRelease = cancel
			case "release failure":
				d.releaseErr = errors.New("cannot confirm key release")
			case "verification":
				d.onRelease = func() { d.phase = "low verify" }
			}
			res, err := e.Run(ctx)
			if res.Completed || res.StagesCompleted != 0 || res.Recoveries != 0 || !d.closed || d.held || !reflect.DeepEqual(d.keys, want) {
				t.Fatalf("result=%+v err=%v keys=%v held=%v", res, err, d.keys, d.held)
			}
			if mode == "release failure" {
				if !errors.Is(err, actuator.ErrInputRelease) || !errors.Is(err, d.releaseErr) {
					t.Fatal(err)
				}
			} else if !errors.Is(err, ErrReflexStopped) {
				t.Fatal(err)
			}
			if mode == "stage deadline" && (!errors.Is(err, ErrStageDeadline) || res.Reflexes != 1) {
				t.Fatal(err)
			}
			if mode == "parent cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if mode == "verification" && !strings.Contains(err.Error(), "user action required") {
				t.Fatal(err)
			}
		})
	}
}

type terminalBlockingDriver struct {
	*terminalDriver
	ignore bool
}

func (d *terminalBlockingDriver) KeyTap(ctx context.Context, key string) error {
	d.keys = append(d.keys, key)
	if d.ignore {
		time.Sleep(25 * time.Millisecond)
		return nil
	}
	return bridge.Wait(ctx, time.Second)
}

func TestTerminalReflexOwnDeadlineRejectsLateInputSuccess(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		r := terminalRecipe()
		r.Choices[0].StopTimeoutMS = 10
		// A one-step cleanup still cannot report a late driver return as success.
		if ignore {
			r.Choices[0].Steps = []recipe.Step{keyTap("ESC")}
		}
		e, base := terminalEngine(r, "low ready")
		d := &terminalBlockingDriver{terminalDriver: base, ignore: ignore}
		e.Driver = d
		res, err := e.Run(context.Background())
		if !errors.Is(err, ErrReflexStopped) || !errors.Is(err, context.DeadlineExceeded) || res.Completed || res.Reflexes != 0 || !reflect.DeepEqual(d.keys, []string{"ESC"}) {
			t.Fatalf("ignore=%t result=%+v err=%v keys=%v", ignore, res, err, d.keys)
		}
	}
}
