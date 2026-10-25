package actuator

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type keyBatchDriver struct {
	*sim.Driver
	events    []string
	intervals [][]int
	err       error
}

func (d *keyBatchDriver) KeyTap(_ context.Context, key string) error {
	d.events = append(d.events, key)
	return nil
}
func (d *keyBatchDriver) TimedKeyTapBatch(_ context.Context, key string, intervals []int) error {
	d.events = append(d.events, "batch:"+key)
	d.intervals = append(d.intervals, append([]int(nil), intervals...))
	return d.err
}

func tap(key string) recipe.Step { return recipe.Step{Action: "key_tap", Key: key} }
func exactWait(ms int) recipe.Step {
	return recipe.Step{Action: "wait", DurationMS: ms, Timing: "exact"}
}
func triple() []recipe.Step {
	return []recipe.Step{tap("E"), exactWait(300), tap("E"), exactWait(300), tap("E")}
}

func TestKeyBatchFreshChecksAndRoleBarrier(t *testing.T) {
	d := &keyBatchDriver{Driver: sim.New(nil, 2)}
	r := Runner{Driver: d, Humanizer: NewHumanizer(1), BeforeStep: func(context.Context, int, recipe.Step) error {
		d.events = append(d.events, "fresh safety")
		return nil
	}, EvaluateCondition: func(context.Context, recipe.Condition) (bool, error) {
		d.events = append(d.events, "fresh role")
		return true, nil
	}}
	steps := []recipe.Step{tap("4"), {Action: "wait_until", Until: &recipe.Condition{ROI: "slot", Equals: "4"}, TimeoutMS: 100}}
	steps = append(steps, triple()...)
	steps = append(steps, tap("3"))
	if err := r.Execute(context.Background(), recipe.Choice{ID: "rotation", Steps: steps}); err != nil {
		t.Fatal(err)
	}
	want := []string{"4", "fresh safety", "fresh role", "fresh safety", "batch:E", "fresh safety", "fresh safety", "3"}
	if !reflect.DeepEqual(d.events, want) || !reflect.DeepEqual(d.intervals, [][]int{{300, 300}}) {
		t.Fatalf("lost safety/role boundary: events=%v intervals=%v", d.events, d.intervals)
	}
}

func TestKeyBatchSafetyFailureDoesNotSendOrReplay(t *testing.T) {
	for _, failAt := range []int{1, 2} {
		d := &keyBatchDriver{Driver: sim.New(nil, 2)}
		failure := errors.New("observed stop")
		checks := 0
		r := Runner{Driver: d, DuringStep: func(context.Context) error {
			checks++
			if checks == failAt {
				return failure
			}
			return nil
		}}
		steps := append(triple(), tap("3"))
		err := r.Execute(context.Background(), recipe.Choice{ID: "rotation", Steps: steps})
		if !errors.Is(err, failure) || len(d.intervals) != failAt-1 || len(d.events) != failAt-1 {
			t.Fatalf("safety failure replayed input: err=%v events=%v checks=%d", err, d.events, checks)
		}
	}
	d := &keyBatchDriver{Driver: sim.New(nil, 2), err: errors.New("input release failed")}
	r := Runner{Driver: d}
	if err := r.Execute(context.Background(), recipe.Choice{ID: "rotation", Steps: append(triple(), tap("3"))}); !errors.Is(err, d.err) || !reflect.DeepEqual(d.events, []string{"batch:E"}) {
		t.Fatalf("failed batch replayed: %v %v", err, d.events)
	}
}

func TestKeyBatchBarriersAndTimingLimits(t *testing.T) {
	for _, tc := range []struct {
		name     string
		steps    []recipe.Step
		consumed int
	}{
		{"triple", triple(), 5},
		{"at limit", []recipe.Step{tap("E"), exactWait(920), tap("E")}, 3},
		{"over limit", []recipe.Step{tap("E"), exactWait(921), tap("E")}, 0},
		{"entire chain over limit", append(triple(), exactWait(300), tap("E")), 0},
		{"different key", []recipe.Step{tap("E"), exactWait(10), tap("3")}, 0},
		{"condition", []recipe.Step{tap("E"), {Action: "wait_until", Until: &recipe.Condition{ROI: "slot", Equals: "1"}, TimeoutMS: 100}, tap("E")}, 0},
		{"hold", []recipe.Step{tap("E"), {Action: "key_hold", Key: "E", DurationMS: 100}, tap("E")}, 0},
		{"humanized", []recipe.Step{tap("E"), {Action: "wait", DurationMS: 100}, tap("E")}, 0},
		{"repeat", []recipe.Step{{Action: "key_tap", Key: "E", Repeat: 2}, exactWait(100), tap("E")}, 0},
		{"invalid", []recipe.Step{tap("E"), exactWait(-1), tap("E")}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, got := keyBatch(tc.steps)
			if got != tc.consumed {
				t.Fatalf("consumed %d, want %d", got, tc.consumed)
			}
		})
	}
}

func TestKeyBatchHeldInputKeepsLocalExecution(t *testing.T) {
	d := &keyBatchDriver{Driver: sim.New(nil, 2)}
	r := Runner{Driver: d}
	steps := []recipe.Step{{Action: "key_down", Key: "W"}}
	steps = append(steps, triple()...)
	steps = append(steps, recipe.Step{Action: "key_up", Key: "W"})
	if err := r.Execute(context.Background(), recipe.Choice{ID: "held", Steps: steps}); err != nil {
		t.Fatal(err)
	}
	if len(d.intervals) != 0 || !reflect.DeepEqual(d.events, []string{"E", "E", "E"}) {
		t.Fatalf("batched while held: %v", d.events)
	}
}

func TestKeyBatchCancelledBeforeDispatch(t *testing.T) {
	d := &keyBatchDriver{Driver: sim.New(nil, 2)}
	r := Runner{Driver: d}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.Execute(ctx, recipe.Choice{ID: "cancel", Steps: triple()}); !errors.Is(err, context.Canceled) || len(d.events) != 0 {
		t.Fatalf("sent canceled batch: %v %v", err, d.events)
	}
}

func TestKeyBatchOverlongChainCannotBatchItsSuffix(t *testing.T) {
	d := &keyBatchDriver{Driver: sim.New(nil, 2)}
	r := Runner{Driver: d}
	steps := append(triple(), exactWait(300), tap("E"))
	if err := r.Execute(context.Background(), recipe.Choice{ID: "long", Steps: steps}); err != nil {
		t.Fatal(err)
	}
	if len(d.intervals) != 0 || !reflect.DeepEqual(d.events, []string{"E", "E", "E", "E"}) {
		t.Fatalf("overlong chain batched a suffix: %v %v", d.events, d.intervals)
	}
}
