package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/agent"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/launch"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/map3d"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/runrecipe"
)

const runUsage = "usage: aliceloop run GAME RECIPE [--provider NAME] [--entry NODE[:TIMEOUT]]... [--adb SERIAL] [--stop-on-blocker=false] [--launch-timeout 3m] [--timeout 10m] [--evidence-root PATH] [--queue DIR]"

// runOptions are run's arguments: GAME is the game's executable or "-" for
// the remembered one, RECIPE a directory, an installed name or a .zip.
type runOptions struct {
	game, recipe  string
	provider      string
	entries       entryFlag
	serial        string
	root, queue   string
	stopOnBlocker bool
	timeout       time.Duration
	launchTimeout time.Duration
	stopKey       string
}

func parseRun(args []string) (runOptions, error) {
	o := runOptions{}
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.StringVar(&o.provider, "provider", "", "the provider profile the model fallback uses for this run, instead of active (config.yaml's providers)")
	fs.Var(&o.entries, "entry", "development: run these nodes instead of the manifest's entries, as NAME[:TIMEOUT]; repeated, in order")
	fs.StringVar(&o.serial, "adb", "", "Android device serial or host:port, for a recipe whose game.platform is android")
	fs.StringVar(&o.root, "evidence-root", "", "evidence root (default ~/.aliceloop/runs)")
	fs.BoolVar(&o.stopOnBlocker, "stop-on-blocker", true, "stop at the first unresolved blocker; false pauses until the screen changes")
	fs.DurationVar(&o.timeout, "timeout", 10*time.Minute, "wall-time cap of an --entry without one of its own")
	fs.DurationVar(&o.launchTimeout, "launch-timeout", launch.DefaultTimeout, "how long a started game may take until its window is ready and on a start screen")
	fs.StringVar(&o.stopKey, "stop-key", "PAUSE", "key that stops the run at once, held keys released (Windows; empty: none)")
	fs.StringVar(&o.queue, "queue", "", "after the --entry sequence, keep the controller connected and run the request files posted to this directory")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return o, err
	}
	if len(pos) != 2 {
		return o, errors.New(runUsage)
	}
	o.game, o.recipe = pos[0], pos[1]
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

// runRecipe runs a recipe against its game (pkg/runrecipe): the window is
// found or the game started from the manifest, the start screen checked,
// and the manifest's entries run in order through one connection.
func runRecipe(ctx context.Context, args []string, c config.Config) error {
	o, err := parseRun(args)
	if err != nil {
		return err
	}
	p, err := runrecipe.Prepare(ctx, o.options(), c)
	if err != nil {
		return err
	}
	defer p.Close()
	ctx, stop := watchStopKey(ctx, o.stopKey)
	defer stop()
	if o.provider != "" {
		fmt.Printf("model fallback: profile %s, %s\n", c.Profile, runrecipe.FallbackStatus(c))
	}
	if o.queue != "" {
		load := func() (*recipe.Loaded, error) { return runrecipe.Load(p.Dir) }
		return serveQueue(ctx, queueSetup{Dir: o.queue, Root: p.Options.Root, Timeout: o.timeout, StopOnBlocker: o.stopOnBlocker,
			Runtime: p.Runtime, Load: load, Factory: p.Target.Factory, Fallback: p.Fallback, ModelPython: p.ModelPython}, p.Loaded, o.entries)
	}
	record, err := p.Run(ctx, func(seq *evidence.Run) { fmt.Printf("evidence: %s\n", seq.Dir) })
	printPlan(p.Loaded, record.PlanReport)
	if err != nil {
		return err
	}
	if !record.Passed {
		return fmt.Errorf("run failed: %s", record.Error)
	}
	fmt.Println("run passed")
	return nil
}

// watchStopKey cancels ctx when key is pressed on the keyboard: a run that
// holds keys for whole legs and fights must stop at once when its owner
// says so, every key released on the way out.
func watchStopKey(ctx context.Context, key string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	if key == "" {
		return ctx, cancel
	}
	go func() {
		t := time.NewTicker(100 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if win32.KeyPressed(key) {
					fmt.Printf("stopped by %s\n", key)
					cancel()
					return
				}
			}
		}
	}()
	return ctx, cancel
}

// options are the parsed flags as runrecipe's options.
func (o runOptions) options() runrecipe.Options {
	return runrecipe.Options{Game: o.game, Recipe: o.recipe, Entries: o.entries,
		Serial: o.serial, Root: o.root, Queue: o.queue != "", StopOnBlocker: o.stopOnBlocker, Timeout: o.timeout, LaunchTimeout: o.launchTimeout}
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

func checkEntries(l *recipe.Loaded, entries []maaext.Entry, def time.Duration) (time.Duration, error) {
	return runrecipe.CheckEntries(l, entries, def)
}

// newRunner is the queue's runner: the driver stays with its controllerCache
// between sessions, and so does the map3d model service pool.
func newRunner(rt maaext.Runtime, factory runrecipe.Factory, stopOnBlocker bool, fb *runrecipe.Fallback, pool *map3d.Pool) *maaext.Runner {
	r := runrecipe.NewRunner(rt, factory, stopOnBlocker, nil, nil, fb)
	r.KeepDriver = true
	r.Map3D = pool
	return r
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
