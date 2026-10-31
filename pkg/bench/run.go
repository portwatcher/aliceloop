package bench

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/runrecipe"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

// Options configure a bench run.
type Options struct {
	// Suite is run, cook-dry or cook; SuiteFile and Digest name the
	// scenario file in the results.
	Suite     string
	SuiteFile string
	Digest    string
	// Seeds above zero replace every scenario's seeds with 1..Seeds.
	Seeds int
	// Out receives <UTC time>-<sha>.json and, in the directory of the same
	// name, every run's evidence.
	Out     string
	Runtime maaext.Runtime
	Face    sim.FaceFunc
	Version string
	// Log receives progress lines.
	Log func(format string, args ...any)
	// Cook is the cook suite's model.
	Cook CookModel
}

// CookModel is the cook suite's model: Guard is the ledger every cook of
// the suite spends from, so the whole suite stays under its ceiling.
type CookModel struct {
	Model harness.Model
	Name  string
	Guard *spend.Guard
	Caps  harness.Caps
}

// Run runs the scenarios and writes the results; path is the results
// file. A seed that could not be set up is an outcome with Error; err is a
// results file that could not be written or a cancelled context.
func Run(ctx context.Context, o Options, scenarios []Scenario) (r *Results, path string, err error) {
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
	tool := ToolInfo(o.Version)
	r = &Results{Schema: Schema, Suite: o.Suite, Started: time.Now().UTC(), Tool: tool, Host: HostInfo(), Maa: maaext.Version(),
		SuiteFile: filepath.ToSlash(o.SuiteFile), SuiteDigest: o.Digest, Model: o.Cook.Name}
	stamp := r.Started.Format("20060102T150405Z") + "-" + tool.ShortCommit()
	root := filepath.Join(o.Out, stamp)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, "", err
	}
	for _, sc := range scenarios {
		if o.Seeds > 0 {
			sc.Seeds = SeedRange(o.Seeds)
		}
		res := ScenarioResult{Name: sc.Name, World: sc.World, Recipe: sc.Recipe, Expect: sc.Expect, CookDry: sc.CookDry}
		dir := filepath.Join(root, "recipes", sc.Name)
		var loaded *recipe.Loaded
		setup := writeRecipe(sc, dir)
		if setup == nil {
			loaded, setup = runrecipe.Load(dir)
		}
		for _, seed := range sc.Seeds {
			if err := ctx.Err(); err != nil {
				return r, "", err
			}
			var out Outcome
			switch {
			case setup != nil:
				out = Outcome{Seed: seed, Error: setup.Error()}
			case o.Suite == SuiteRun:
				out = o.runSeed(ctx, root, sc, seed, loaded)
			default:
				out = o.cookSeed(ctx, root, sc, seed)
			}
			out.AsExpected = expected(o.Suite, sc, out)
			o.Log("%s seed %d: %s", sc.Name, seed, out.line())
			res.Outcomes = append(res.Outcomes, out)
		}
		res.Summarize()
		r.Scenarios = append(r.Scenarios, res)
	}
	r.Ended = time.Now().UTC()
	path = filepath.Join(o.Out, stamp+".json")
	return r, path, r.Write(path)
}

// expected compares an outcome with what the scenario expects of it.
func expected(suite string, sc Scenario, o Outcome) bool {
	switch {
	case o.Error != "":
		return false
	case suite == SuiteCookDry:
		return o.Passed == (sc.CookDry == Verified)
	case suite == SuiteCook || sc.Expect.Pass:
		return o.Passed
	}
	return !o.Passed && o.FailAt == sc.Expect.FailAt
}

func (o Outcome) line() string {
	if o.Error != "" {
		return "error: " + o.Error
	}
	status := "passed"
	if !o.Passed {
		status = "failed"
		if o.FailAt != "" {
			status += " at " + o.FailAt
		}
		if o.Reason != "" {
			status += ": " + o.Reason
		}
	}
	if !o.AsExpected {
		status += " (unexpected)"
	}
	return fmt.Sprintf("%s in %.1fs, %d steps, %d traps", status, o.WallS, o.Steps, o.TrapHits)
}

// newWorld builds the scenario's world for a seed.
func newWorld(sc Scenario, seed uint64, face sim.FaceFunc) (sim.World, error) {
	if sc.World == sim.WorldPatrol {
		return sim.NewPatrolWorld(sc.Perturbations, seed, face)
	}
	return sim.NewMenuWorld(sc.Perturbations, seed, face)
}

// runSeed runs the recipe's entry from its start screen through the
// engine `aliceloop run` uses: Maa's Tasker and OCR on the world as a
// custom controller, the first unresolved blocker ending the run, no model.
func (o Options) runSeed(ctx context.Context, root string, sc Scenario, seed uint64, loaded *recipe.Loaded) Outcome {
	out := Outcome{Seed: seed}
	world, err := newWorld(sc, seed, o.Face)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	seq, err := evidence.Open(filepath.Join(root, "runs", sc.Name), fmt.Sprintf("seed-%d", seed), evidence.NewRunID(time.Now()))
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Evidence = filepath.ToSlash(seq.Dir)
	factory := func(ctx context.Context) (maa.CustomController, *maa.Controller, error) {
		return &maaext.DriverController{Driver: world, Ctx: ctx}, nil, nil
	}
	log := func(format string, a ...any) { o.Log("%s seed %d: "+format, append([]any{sc.Name, seed}, a...)...) }
	runner := runrecipe.NewRunner(o.Runtime, factory, true, log, nil, nil)
	runner.Decider = firstListed{}
	timeout := time.Duration(sc.Budget.Timeout)
	plan := maaext.Plan{StartScreens: loaded.Game.StartScreens(), Steps: []maaext.Step{{Entry: maaext.Entry{Name: loaded.Entry, Timeout: timeout}}}}
	rctx, cancel := context.WithTimeout(ctx, timeout+time.Minute)
	start := time.Now()
	report, runErr := runner.RunPlan(rctx, loaded, plan, seq, runrecipe.EntryRuns(seq))
	out.WallS = round(time.Since(start).Seconds(), 2)
	cancel()
	out.World = world.Record()
	werr := seq.WriteJSON("bench.json", map[string]any{"scenario": sc.Name, "seed": seed, "perturbations": sc.Perturbations, "report": report, "world": out.World})
	if err := errors.Join(runErr, werr, seq.Close()); err != nil && ctx.Err() == nil {
		out.Error = err.Error()
	}
	score(&out, sc, report, world.Reached())
	return out
}

// score judges a run from the engine's report, its evidence and the
// world's record: a pass needs the engine's pass, the world at its goal,
// no trap tapped and the steps within the budget.
func score(out *Outcome, sc Scenario, report maaext.PlanReport, reached bool) {
	out.TrapHits = len(out.World.Traps)
	if s := report.Start; s != nil {
		out.Blockers += s.Blockers
	}
	var entry *maaext.StepOutcome
	if len(report.Entries) > 0 {
		entry = &report.Entries[len(report.Entries)-1]
	}
	if entry != nil && entry.Report != nil {
		e := readEvents(entry.Report.Dir)
		out.Steps, out.Events, out.Blockers = e.steps, e.events, out.Blockers+e.blockers
		out.FailAt, out.Screen = e.failAt, e.screen
	}
	switch {
	case report.Start != nil && !report.Start.Accepted:
		out.FailAt, out.Screen, out.Reason = "start", report.Start.Screen, report.Error
	case !report.Passed:
		out.Reason = report.Error
		if entry != nil && entry.Error != "" {
			out.Reason = entry.Error
		}
	case out.TrapHits > 0:
		out.Reason = "tapped " + strings.Join(out.World.Traps, ", ")
	case !reached:
		out.Reason = "the engine passed but the world is not at its goal" + where(out.World)
	case sc.Budget.Steps > 0 && out.Steps > sc.Budget.Steps:
		out.Reason = fmt.Sprintf("took %d steps, budget %d", out.Steps, sc.Budget.Steps)
	default:
		out.Passed = out.Error == ""
		out.FailAt, out.Screen = "", ""
		return
	}
	if out.FailAt == "" && entry != nil && entry.Report != nil {
		out.FailAt = entry.Report.FailedNode
	}
}

func where(r sim.Record) string {
	if r.Waypoints > 0 {
		return fmt.Sprintf(" (collected %d of %d)", r.Collected, r.Waypoints)
	}
	return " (on " + r.Page + ")"
}

// entryEvents is what the scorer reads from an entry's events.jsonl.
type entryEvents struct {
	steps, events, blockers int
	failAt, screen          string
}

// readEvents counts an entry's steps (every Maa pipeline action and every
// step of an AliceNavigate leg) and blockers, and finds where it failed:
// the last node that acted before the first blocker, which is the node
// whose next step was not found or whose action failed, and the screen
// the blocker was raised on.
func readEvents(dir string) entryEvents {
	var e entryEvents
	f, err := os.Open(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return e
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	lastAction := ""
	for sc.Scan() {
		var ev struct {
			evidence.Event
			Detail json.RawMessage `json:"detail"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		e.events++
		switch ev.Kind {
		case "maa.action":
			e.steps++
			if ev.Node != "" {
				lastAction = ev.Node
			}
		case "AliceNavigate.step":
			e.steps++
		case "AliceResolve":
			// The chain records a blocker when it is raised (not ok, no
			// error) and again when it is resolved or not.
			if ev.OK || ev.Error != "" {
				continue
			}
			e.blockers++
			if e.blockers == 1 {
				var d struct {
					Blocker struct {
						Screen string `json:"screen"`
					} `json:"blocker"`
				}
				json.Unmarshal(ev.Detail, &d)
				e.failAt, e.screen = lastAction, d.Blocker.Screen
			}
		}
	}
	if e.blockers == 0 {
		e.failAt = lastAction
	}
	return e
}
