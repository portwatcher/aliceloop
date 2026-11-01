package maaext

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

func TestPlanStepsFromTheManifest(t *testing.T) {
	b := recipe.MenuChain()
	b.Entries = []recipe.Entry{
		{Name: "Start", Timeout: "2m", SkipWhen: "Sig.Teleported"},
		{Name: "Done", Timeout: "30s", Optional: true, Repeat: &recipe.Repeat{Until: "Sig.Main", Max: 3, From: "Start"}},
	}
	dir := filepath.Join(t.TempDir(), "recipe")
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
	l, err := recipe.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	steps, err := StepsFromRecipe(l)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 2 || steps[0].SkipWhen.Name != "Sig.Teleported" || steps[0].Timeout != 2*time.Minute ||
		!steps[1].Optional || steps[1].Until.Name != "Sig.Main" || steps[1].Max != 3 || steps[1].From != 0 {
		t.Fatalf("steps %+v", steps)
	}
	if got := (Plan{Steps: steps}).MaxDuration(); got != 3*(2*time.Minute+30*time.Second) {
		t.Fatalf("max duration %s", got)
	}
}

func menuPlanRunner(t *testing.T, seq *evidence.Run) (*Runner, *sim.Menu, *recipe.Loaded) {
	t.Helper()
	rt := testRuntime(t, seq.MaaLogDir())
	menu := sim.GenshinMenu()
	menu.Face = cjkFace(t, 20)
	dir := filepath.Join(t.TempDir(), "recipe")
	if err := recipe.MenuChain().Write(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := recipe.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := &Runner{Runtime: rt, Decider: &preferDecider{label: "角色"}, Resolvers: resolver.Chain{Last: resolver.Stop{}},
		NewController: func(ctx context.Context) (maa.CustomController, *maa.Controller, error) {
			return &DriverController{Driver: menu, Ctx: ctx}, nil, nil
		}}
	return r, menu, loaded
}

// A run's session owns the driver it opened, so whatever is still down is
// released when it ends; the queue shares one driver between sessions and
// closes it itself. A workbench owns its driver too, across recipe reloads.
func TestSessionOwnersCloseTheDriver(t *testing.T) {
	plan := Plan{StartScreens: []string{"main"}, Steps: []Step{{Entry: Entry{Name: "Start", Timeout: time.Minute}}}}
	for _, keep := range []bool{false, true} {
		seq, err := evidence.Open(t.TempDir(), "menu_chain", evidence.NewRunID(time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		defer seq.Close()
		r, menu, loaded := menuPlanRunner(t, seq)
		driver := &closeCountingDriver{TargetDriver: menu}
		r.KeepDriver = keep
		r.NewController = func(ctx context.Context) (maa.CustomController, *maa.Controller, error) {
			return &DriverController{Driver: driver, Ctx: ctx}, nil, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if _, err := r.RunPlan(ctx, loaded, plan, seq, entryRuns(seq)); err != nil {
			t.Fatalf("keep %v: %v", keep, err)
		}
		want := 1
		if keep {
			want = 0
		}
		if driver.closes != want {
			t.Fatalf("keep %v: driver closed %d times, want %d", keep, driver.closes, want)
		}
	}

	rt := testRuntime(t, IdleLogDir())
	driver := &closeCountingDriver{TargetDriver: sim.GenshinMenu()}
	w, err := OpenWorkbench(WorkbenchOptions{Runtime: rt, Custom: &DriverController{Driver: driver, Ctx: context.Background()}})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Load("", node.Catalog{}, nil, nil); err != nil || driver.closes != 0 {
		t.Fatalf("a reload closed the driver: err %v, closes %d", err, driver.closes)
	}
	if err := errors.Join(w.Close(), w.Close()); err != nil || driver.closes != 1 {
		t.Fatalf("workbench close: err %v, closes %d", err, driver.closes)
	}
}

func entryRuns(seq *evidence.Run) func(int, string, int) (*evidence.Run, error) {
	return func(i int, name string, pass int) (*evidence.Run, error) {
		return evidence.Open(seq.Dir, "entries", fmt.Sprintf("%02d-%s-%d", i+1, name, pass))
	}
}

// TestRunPlanSkipsRepeatsAndContinues: the menu chain runs once, its second
// listing is skipped on the teleported page, a repeat runs to its cap
// without its until node, an optional entry fails on its blocker and the
// sequence goes on.
func TestRunPlanSkipsRepeatsAndContinues(t *testing.T) {
	seq, err := evidence.Open(t.TempDir(), "menu_chain", evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer seq.Close()
	r, menu, loaded := menuPlanRunner(t, seq)
	min := time.Minute
	plan := Plan{StartScreens: []string{"main"}, Steps: []Step{
		{Entry: Entry{Name: "Start", Timeout: min}, SkipWhen: &ProbeNode{Name: "Sig.Teleported"}},
		{Entry: Entry{Name: "Start", Timeout: min}, SkipWhen: &ProbeNode{Name: "Sig.Teleported"}},
		{Entry: Entry{Name: "Done", Timeout: min}, Until: &ProbeNode{Name: "Sig.Main"}, Max: 2, From: 2},
		{Entry: Entry{Name: "Blocked", Timeout: min}, Optional: true},
		{Entry: Entry{Name: "Done", Timeout: min}},
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	report, err := r.RunPlan(ctx, loaded, plan, seq, entryRuns(seq))
	if err != nil {
		t.Fatal(err)
	}
	if !report.Passed || report.Start == nil || !report.Start.Accepted || report.Start.Screen != "main" {
		t.Fatalf("report %+v start %+v", report, report.Start)
	}
	want := []string{"Start#1 passed", "Start#1 skipped", "Done#1 passed", "Done#2 passed", "Blocked#1 failed", "Done#1 passed"}
	var got []string
	for _, e := range report.Entries {
		got = append(got, fmt.Sprintf("%s#%d %s", e.Name, e.Pass, e.Outcome))
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("entries %v, want %v", got, want)
	}
	if len(report.Repeats) != 1 || report.Repeats[0].Passes != 2 || report.Repeats[0].Hit {
		t.Fatalf("repeats %+v", report.Repeats)
	}
	if visits, _ := menu.Visits(); visits[len(visits)-1] != "teleported" {
		t.Fatalf("visits %v", visits)
	}
	if kinds := eventKinds(t, seq.Dir); kinds["probe:ok"] < 5 {
		t.Fatalf("sequence events %v", kinds)
	}
}

// A game on another screen is a blocker a recovery can clear: the model runs
// the recipe's own node, the check repeats and the entries go on.
func TestStartScreenBlockerReachesTheModelsRecovery(t *testing.T) {
	seq, err := evidence.Open(t.TempDir(), "menu_chain", evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer seq.Close()
	rt := testRuntime(t, seq.MaaLogDir())
	menu := sim.GenshinMenu()
	menu.Face = cjkFace(t, 20)
	menu.Page = "character"
	b := recipe.MenuChain()
	b.Nodes = append(b.Nodes, recipe.Node{Name: "Back", Recognition: recipe.Recognition{Type: recipe.OCR, OCR: &recipe.OCRParams{Expected: []string{"^返回$"}}}, Action: recipe.Action{Type: recipe.Click}})
	b.Recoveries = []recipe.Recovery{{Node: "Back", Description: "go back to the main menu"}}
	dir := filepath.Join(t.TempDir(), "recipe")
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := recipe.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	model := resolver.Model{Decider: &preferDecider{label: "main menu"}, Settle: 100 * time.Millisecond}
	r := &Runner{Runtime: rt, Decider: &preferDecider{label: "角色"}, Resolvers: resolver.Chain{Resolvers: []resolver.Resolver{model}, Last: resolver.Stop{}},
		NewController: func(ctx context.Context) (maa.CustomController, *maa.Controller, error) {
			return &DriverController{Driver: menu, Ctx: ctx}, nil, nil
		}}
	plan := Plan{StartScreens: []string{"main"}, Steps: []Step{{Entry: Entry{Name: "Start", Timeout: time.Minute}}}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	report, err := r.RunPlan(ctx, loaded, plan, seq, entryRuns(seq))
	if err != nil {
		t.Fatal(err)
	}
	if !report.Passed || !report.Start.Accepted || report.Start.Blockers != 1 || report.Start.Screen != "main" {
		t.Fatalf("report %+v start %+v", report, report.Start)
	}
	visits, _ := menu.Visits()
	if visits[len(visits)-1] != "teleported" {
		t.Fatalf("visits %v", visits)
	}
}

// TestRunPlanStopsOnAnotherStartScreen: the stop resolver ends the run
// before any entry when the game is not on a start screen.
func TestRunPlanStopsOnAnotherStartScreen(t *testing.T) {
	seq, err := evidence.Open(t.TempDir(), "menu_chain", evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer seq.Close()
	r, menu, loaded := menuPlanRunner(t, seq)
	plan := Plan{StartScreens: []string{"source"}, Steps: []Step{{Entry: Entry{Name: "Start", Timeout: time.Minute}}}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	report, err := r.RunPlan(ctx, loaded, plan, seq, entryRuns(seq))
	if err != nil {
		t.Fatal(err)
	}
	if report.Passed || report.Start.Accepted || report.Start.Blockers != 1 || len(report.Entries) != 0 || report.Error == "" {
		t.Fatalf("report %+v start %+v", report, report.Start)
	}
	if _, taps := menu.Visits(); taps != 0 {
		t.Fatalf("%d taps before the start screen", taps)
	}
}
