package loop

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestClosedLoopSelfTest(t *testing.T) {
	if e := SelfTest(context.Background(), io.Discard); e != nil {
		t.Fatal(e)
	}
}
func TestOrderedTasksCheckpointAndResume(t *testing.T) {
	r, e := recipe.Load("../../examples/gacha_daily.alice.yaml")
	if e != nil {
		t.Fatal(e)
	}
	r.Target.Driver = "sim"
	path := filepath.Join(t.TempDir(), "progress.json")
	engine := &Engine{Recipe: r, Driver: sim.New(nil, 4), Decider: decider.RuleHeuristicDecider{}, StatePath: path, MaxTicks: 1}
	result, e := engine.Run(context.Background())
	if !errors.Is(e, ErrTickLimit) || result.TasksCompleted != 1 {
		t.Fatalf("partial run=%+v err=%v", result, e)
	}
	progress, e := recipe.LoadProgress(path)
	if e != nil || progress.TaskIndex != 1 || progress.RecipeHash == "" {
		t.Fatalf("checkpoint=%+v err=%v", progress, e)
	}
	engine = &Engine{Recipe: r, Driver: sim.New(nil, 4), Decider: decider.RuleHeuristicDecider{}, StatePath: path, Resume: true, MaxTicks: 3}
	result, e = engine.Run(context.Background())
	if e != nil || !result.Completed || result.Ticks != 2 || result.TasksCompleted != 3 {
		t.Fatalf("resume replayed completed tasks: %+v %v", result, e)
	}
	r.Name = "changed"
	engine = &Engine{Recipe: r, Driver: sim.New(nil, 4), Decider: decider.RuleHeuristicDecider{}, StatePath: path, Resume: true}
	if _, e = engine.Run(context.Background()); e == nil {
		t.Fatal("accepted checkpoint from different recipe")
	}
}
