package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/agent"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/launch"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

const runUsage = "usage: aliceloop run GAME RECIPE [--entry NODE[:TIMEOUT]]... [--controller native|maa] [--adb SERIAL] [--stop-on-blocker=false] [--launch-timeout 3m] [--timeout 10m] [--evidence-root PATH] [--queue DIR]"

// runOptions are run's arguments: GAME is the game's executable or "-" for
// the remembered one, RECIPE a directory, an installed name or a .zip.
type runOptions struct {
	game, recipe  string
	entries       entryFlag
	controller    string
	serial        string
	root, queue   string
	stopOnBlocker bool
	timeout       time.Duration
	launchTimeout time.Duration
	controllerSet bool
}

func parseRun(args []string) (runOptions, error) {
	o := runOptions{}
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.Var(&o.entries, "entry", "development: run these nodes instead of the manifest's entries, as NAME[:TIMEOUT]; repeated, in order")
	fs.StringVar(&o.controller, "controller", defaultController(), "native (AliceLoop's Win32 driver and elevated helper) or maa (Maa's own Win32 or ADB controller)")
	fs.StringVar(&o.serial, "adb", "", "Android device serial or host:port, for a recipe whose game.platform is android")
	fs.StringVar(&o.root, "evidence-root", "", "evidence root (default ~/.aliceloop/runs)")
	fs.BoolVar(&o.stopOnBlocker, "stop-on-blocker", true, "stop at the first unresolved blocker; false pauses until the screen changes")
	fs.DurationVar(&o.timeout, "timeout", 10*time.Minute, "wall-time cap of an --entry without one of its own")
	fs.DurationVar(&o.launchTimeout, "launch-timeout", launch.DefaultTimeout, "how long a started game may take until its window is ready and on a start screen")
	fs.StringVar(&o.queue, "queue", "", "after the --entry sequence, keep the controller connected and run the request files posted to this directory")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return o, err
	}
	if len(pos) != 2 {
		return o, errors.New(runUsage)
	}
	o.game, o.recipe = pos[0], pos[1]
	fs.Visit(func(f *flag.Flag) { o.controllerSet = o.controllerSet || f.Name == "controller" })
	if o.controller != "native" && o.controller != "maa" {
		return o, fmt.Errorf("--controller must be native or maa")
	}
	if o.launchTimeout <= 0 {
		return o, fmt.Errorf("--launch-timeout must be positive")
	}
	return o, nil
}

// parseInterspersed parses flags anywhere among the positional arguments.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if args = fs.Args(); len(args) == 0 {
			return pos, nil
		}
		pos, args = append(pos, args[0]), args[1:]
	}
}

// runRecipe runs a recipe against its game: the window is found or the game
// started from the manifest, the start screen checked, and the manifest's
// entries run in order through one connection. A run makes no model calls:
// AliceDecide with several eligible candidates fails into the resolver
// chain instead.
func runRecipe(ctx context.Context, args []string, c config.Config) error {
	o, err := parseRun(args)
	if err != nil {
		return err
	}
	dir, cleanup, err := resolveRecipe(o.recipe, library())
	if err != nil {
		return err
	}
	defer cleanup()
	l, err := recipe.Load(dir)
	if err != nil {
		return err
	}
	l.SetAndroid(l.Game.Platform == recipe.PlatformAndroid)
	plan := maaext.Plan{}
	if len(o.entries) > 0 {
		if _, err := checkEntries(l, o.entries, o.timeout); err != nil {
			return err
		}
		for _, e := range o.entries {
			plan.Steps = append(plan.Steps, maaext.Step{Entry: e})
		}
	} else if o.queue == "" {
		if plan.Steps, err = maaext.StepsFromRecipe(l); err != nil {
			return err
		}
		// --entry is for development from any screen; the manifest's
		// sequence starts from its start screens.
		plan.StartScreens = l.Game.StartScreens()
	}
	if o.root == "" {
		o.root = filepath.Join(config.HomeDir(), "runs")
	}
	rt := maaext.Runtime{RuntimeDir: c.RuntimeDir, LibraryPath: c.MAALibPath, ResourcePath: c.MAAResourcePath}
	t, err := prepareTarget(ctx, o, l, c, rt)
	if err != nil {
		return err
	}
	plan.StartSettle = t.settle
	if o.queue != "" {
		load := func() (*recipe.Loaded, error) {
			l, err := recipe.Load(dir)
			if err == nil {
				l.SetAndroid(l.Game.Platform == recipe.PlatformAndroid)
			}
			return l, err
		}
		return serveQueue(ctx, queueSetup{Dir: o.queue, Root: o.root, Timeout: o.timeout, StopOnBlocker: o.stopOnBlocker,
			Runtime: rt, Load: load, Factory: t.factory}, l, o.entries)
	}
	seq, err := evidence.Open(o.root, l.Name, evidence.NewRunID(time.Now()))
	if err != nil {
		return err
	}
	fmt.Printf("evidence: %s\n", seq.Dir)
	record := runRecord{Recipe: l.Name, RecipeDir: dir, Game: t.record, Controller: o.controller, Started: time.Now().Format(time.RFC3339)}
	// Every entry and probe has its own cap; this bounds the whole run,
	// the connection and up to an hour of paused blockers included.
	rctx, cancel := context.WithTimeout(ctx, plan.MaxDuration()+plan.StartSettle+time.Hour)
	defer cancel()
	report, err := newRunner(rt, t.factory, o.stopOnBlocker).RunPlan(rctx, l, plan, seq, entryRuns(seq))
	record.PlanReport, record.Ended = report, time.Now().Format(time.RFC3339)
	err = errors.Join(err, seq.WriteJSON("run.json", record), seq.Close())
	printPlan(l, report)
	if err != nil {
		return err
	}
	if !report.Passed {
		return fmt.Errorf("run failed: %s", report.Error)
	}
	fmt.Println("run passed")
	return nil
}

// runRecord is the run's run.json: the target and every entry's outcome.
type runRecord struct {
	Recipe     string     `json:"recipe"`
	RecipeDir  string     `json:"recipe_dir"`
	Game       gameRecord `json:"game"`
	Controller string     `json:"controller"`
	Started    string     `json:"started"`
	Ended      string     `json:"ended"`
	maaext.PlanReport
}

// entryRuns opens each pass of an entry under the run's own directory:
// entries/<NN>-<name>-<pass>.
func entryRuns(seq *evidence.Run) func(int, string, int) (*evidence.Run, error) {
	return func(i int, name string, pass int) (*evidence.Run, error) {
		return evidence.Open(seq.Dir, "entries", fmt.Sprintf("%02d-%s-%d", i+1, name, pass))
	}
}

// printPlan prints one line per entry pass and per repeat block.
func printPlan(l *recipe.Loaded, report maaext.PlanReport) {
	if s := report.Start; s != nil {
		fmt.Printf("start screen: %s (want %s)\n", s.Screen, strings.Join(s.Want, " or "))
	}
	for _, e := range report.Entries {
		line := fmt.Sprintf("%2d %-14s pass %d  %s", e.Index+1, e.Name, e.Pass, e.Outcome)
		switch {
		case e.Outcome == maaext.OutcomeSkipped:
			line += " (" + e.SkipWhen + " hit)"
		case e.Outcome == maaext.OutcomeFailed && e.Optional:
			line += " (optional): " + e.Error
		case e.Outcome == maaext.OutcomeFailed:
			line += ": " + e.Error
		}
		if e.Report != nil && e.Report.Dir != "" {
			line += "  " + e.Report.Dir
		}
		fmt.Println(line)
	}
	for _, r := range report.Repeats {
		end := "max passes"
		if r.Hit {
			end = r.Until + " hit"
		}
		fmt.Printf("repeat %s..%s: %d passes, %s\n", l.Entries[r.From].Name, l.Entries[r.To].Name, r.Passes, end)
	}
}

// checkEntries refuses entries the recipe does not define, gives the
// entries without a cap of their own def, and returns the sum of the caps.
func checkEntries(l *recipe.Loaded, entries []maaext.Entry, def time.Duration) (time.Duration, error) {
	var total time.Duration
	for i := range entries {
		name := entries[i].Name
		if !slices.ContainsFunc(l.Nodes, func(n recipe.Node) bool { return n.Name == name }) {
			return 0, fmt.Errorf("entry node %q is not defined", name)
		}
		if entries[i].Timeout <= 0 {
			entries[i].Timeout = def
		}
		total += entries[i].Timeout
	}
	return total, nil
}

func newRunner(rt maaext.Runtime, factory func(context.Context) (maa.CustomController, *maa.Controller, error), stopOnBlocker bool) *maaext.Runner {
	runner := &maaext.Runner{Runtime: rt, NewController: factory,
		Notify: resolver.LogNotifier{Printf: func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }}}
	if stopOnBlocker {
		runner.Resolvers.Last = resolver.Stop{}
	}
	return runner
}

// evidenceRuns opens one evidence run per entry under root (--queue).
func evidenceRuns(root, name string) func(string) (*evidence.Run, error) {
	return func(string) (*evidence.Run, error) {
		return evidence.Open(root, name, evidence.NewRunID(time.Now()))
	}
}

// printSequence prints each entry's evidence directory and returns err
// joined with the failure of the entry that failed (--queue).
func printSequence(entries []maaext.Entry, reports []agent.RunReport, err error) error {
	for i, report := range reports {
		label := ""
		if len(entries) > 1 {
			label = entries[i].Name + " "
		}
		fmt.Printf("%sevidence: %s\n", label, report.Dir)
	}
	return errors.Join(err, sequenceFailure(entries, reports))
}

// sequenceFailure describes the failed entry of a sequence, or is nil.
func sequenceFailure(entries []maaext.Entry, reports []agent.RunReport) error {
	for i, report := range reports {
		if report.Success {
			continue
		}
		label := ""
		if len(entries) > 1 {
			label = entries[i].Name + " "
		}
		return fmt.Errorf("%srun failed at %s (%s): %s", label, report.FailedNode, report.FailedKind, firstNonEmpty(report.FailedText, report.Error))
	}
	return nil
}

// entryFlag collects --entry NAME[:TIMEOUT] in order.
type entryFlag []maaext.Entry

func (f *entryFlag) String() string {
	var names []string
	for _, e := range *f {
		names = append(names, e.Name)
	}
	return strings.Join(names, ",")
}

func (f *entryFlag) Set(v string) error {
	name, spec, hasTimeout := strings.Cut(v, ":")
	if name == "" {
		return errors.New("entry needs a node name")
	}
	e := maaext.Entry{Name: name}
	if hasTimeout {
		d, err := time.ParseDuration(spec)
		if err != nil || d <= 0 {
			return fmt.Errorf("entry %s: %q is not a positive duration", name, spec)
		}
		e.Timeout = d
	}
	*f = append(*f, e)
	return nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
