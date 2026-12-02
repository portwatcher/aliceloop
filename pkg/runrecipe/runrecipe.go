// Package runrecipe is `aliceloop run GAME RECIPE` as a function the CLI
// and the console both call: resolve the recipe, find or start the game,
// check the start screen and run the manifest's entries through one
// connection, with the evidence under ~/.aliceloop/runs. A run's only model
// use is the bounded Fallback (fallback.go): AliceDecide's ranking and the
// model-backed resolver, under the run's dollar and call caps; without a
// configured key or cap a run makes no model calls.
package runrecipe

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/deps"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/launch"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/map3d"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
	"github.com/portwatcher/aliceloop/pkg/sight"
	"github.com/portwatcher/aliceloop/pkg/stopkey"
)

// Options are run's arguments: Game is the game's executable or "-" for
// the remembered one, Recipe a directory, an installed name or a .zip.
type Options struct {
	Game, Recipe string
	// Entries run instead of the manifest's entries (development, from
	// any screen); each gets Timeout when it has no cap of its own.
	Entries []maaext.Entry
	// Serial is the Android device of an android recipe.
	Serial string
	// Root is the evidence root (default ~/.aliceloop/runs).
	Root string
	// Queue prepares the target for run --queue: without Entries, no plan.
	Queue         bool
	StopOnBlocker bool
	// NoSelfCalibrate skips the camera's calibration a recipe asks for
	// before its first entry (recipe.SelfCalibrate). A run of --entry nodes
	// never calibrates: it starts from any screen.
	NoSelfCalibrate bool
	Timeout         time.Duration
	LaunchTimeout   time.Duration
	// Log receives progress lines (default stderr).
	Log func(format string, args ...any)
	// Notify receives blocker notices besides the log.
	Notify resolver.Notifier
	// Library and Games default to ~/.aliceloop/recipes and games.json.
	Library recipe.Library
	Games   launch.Games
	// Deps are what Preflight requires (default deps.ForRecipe of the
	// configuration and the recipe's classifier models); Launcher finds
	// and starts the game (default launch.Native).
	Deps     []deps.Dependency
	Launcher launch.System
	// stopKey is the run's stop key and onStopKey what the driver calls
	// when an elevated game's helper saw it (Prepare sets both).
	stopKey   stopkey.Key
	onStopKey func()
}

func (o *Options) defaults() {
	if o.Timeout <= 0 {
		o.Timeout = 10 * time.Minute
	}
	if o.LaunchTimeout <= 0 {
		o.LaunchTimeout = launch.DefaultTimeout
	}
	if o.Log == nil {
		o.Log = func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }
	}
	if o.Library.Root == "" {
		o.Library = Library()
	}
	if o.Games.Path == "" {
		o.Games = Games()
	}
	if o.Root == "" {
		o.Root = filepath.Join(config.HomeDir(), "runs")
	}
	if o.Launcher == nil {
		o.Launcher = launch.Native()
	}
}

// Prepared is a recipe loaded and a game connected-to-be: everything a run
// needs before its evidence opens.
type Prepared struct {
	Options Options
	Dir     string
	Loaded  *recipe.Loaded
	Plan    maaext.Plan
	Target  Target
	Runtime maaext.Runtime
	// Fallback is the run's bounded model use, or why it has none.
	Fallback *Fallback
	// ModelPython runs the local model service of map3d legs (config
	// model_python); empty refuses them.
	ModelPython string
	// StopKey stops the run from anywhere on the desktop (stop_hotkey).
	StopKey stopkey.Key
	// stopped is closed when the elevated helper saw the stop key.
	stopped     chan struct{}
	stoppedOnce sync.Once
	cleanup     func()
}

// WatchStop ends ctx when the player presses the stop key: the player at
// the game stops the run with it, as Ctrl-C does in its terminal and Stop
// on the console's Run page. An elevated game keeps the key from this
// process; its helper sees it and the driver reports it here. A queued run
// (aliceloop run --queue) watches the same way.
func (p *Prepared) WatchStop(ctx context.Context) (context.Context, func()) {
	o := p.Options
	ctx, release := stopkey.Watch(ctx, p.StopKey, func(note string) { o.Log("%s", note) })
	ctx, stopRun := context.WithCancelCause(ctx)
	go func() {
		select {
		case <-p.stopped:
			stopRun(stopkey.Stopped{Key: p.StopKey.Name})
		case <-ctx.Done():
		}
	}()
	if !p.StopKey.Off() {
		o.Log("press %s anywhere to stop the run", p.StopKey.Name)
	}
	return ctx, func() { stopRun(nil); release() }
}

// Close removes a recipe unpacked from a .zip for this run.
func (p *Prepared) Close() {
	if p.cleanup != nil {
		p.cleanup()
	}
}

// Prepare resolves and loads the recipe, builds the plan, checks the
// run's prerequisites (Preflight) and finds or starts the game.
func Prepare(ctx context.Context, o Options, c config.Config) (*Prepared, error) {
	o.defaults()
	stop, err := stopkey.Parse(c.StopHotkey)
	if err != nil {
		return nil, err
	}
	dir, cleanup, err := ResolveRecipe(o.Recipe, o.Library)
	if err != nil {
		return nil, err
	}
	p := &Prepared{Options: o, Dir: dir, cleanup: cleanup, ModelPython: c.ModelPython, StopKey: stop, stopped: make(chan struct{}),
		Runtime: maaext.Runtime{RuntimeDir: c.RuntimeDir, LibraryPath: c.MAALibPath, ResourcePath: c.MAAResourcePath}}
	if err := p.load(); err != nil {
		p.Close()
		return nil, err
	}
	if err := Preflight(ctx, o, p.Loaded, c); err != nil {
		p.Close()
		return nil, err
	}
	p.Fallback = ModelFallback(ctx, c)
	p.Fallback.ForRecipe(p.Loaded)
	o.Log("%s", p.Fallback)
	o.stopKey, o.onStopKey = stop, func() { p.stoppedOnce.Do(func() { close(p.stopped) }) }
	if p.Target, err = PrepareTarget(ctx, o, p.Loaded, c, p.Runtime); err != nil {
		p.Close()
		return nil, err
	}
	p.Plan.StartSettle = p.Target.Settle
	return p, nil
}

func (p *Prepared) load() error {
	l, err := Load(p.Dir)
	if err != nil {
		return err
	}
	p.Loaded = l
	o := p.Options
	if len(o.Entries) > 0 {
		if _, err := CheckEntries(l, o.Entries, o.Timeout); err != nil {
			return err
		}
		for _, e := range o.Entries {
			p.Plan.Steps = append(p.Plan.Steps, maaext.Step{Entry: e})
		}
	} else if !o.Queue {
		if p.Plan.Steps, err = maaext.StepsFromRecipe(l); err != nil {
			return err
		}
		// Entries are for development from any screen; the manifest's
		// sequence starts from its start screens.
		p.Plan.StartScreens = l.Game.StartScreens()
	}
	return nil
}

// Load loads a recipe directory for its platform.
func Load(dir string) (*recipe.Loaded, error) {
	l, err := recipe.Load(dir)
	if err == nil {
		l.SetAndroid(l.Game.Platform == recipe.PlatformAndroid)
	}
	return l, err
}

// Record is the run's run.json: the target and every entry's outcome.
// RecipeDigest is the SHA-256 of the recipe.json that ran, so a cook
// revising the recipe from this run can tell whether it is the same one.
type Record struct {
	Recipe       string     `json:"recipe"`
	RecipeDir    string     `json:"recipe_dir"`
	RecipeDigest string     `json:"recipe_digest,omitempty"`
	Game         GameRecord `json:"game"`
	Controller   string     `json:"controller"`
	Started      string     `json:"started"`
	Ended        string     `json:"ended"`
	// Model is the fallback's use: its provider and caps, the calls made
	// and refused, and what they charged.
	Model *ModelRecord `json:"model,omitempty"`
	maaext.PlanReport
}

// Run opens the run's evidence, calls opened with it, runs the plan and
// writes run.json. The report says whether the run passed; err is a
// session that could not open or evidence that could not be written.
func (p *Prepared) Run(ctx context.Context, opened func(*evidence.Run)) (Record, error) {
	o := p.Options
	seq, err := evidence.Open(o.Root, p.Loaded.Name, evidence.NewRunID(time.Now()))
	if err != nil {
		return Record{}, err
	}
	if opened != nil {
		opened(seq)
	}
	record := Record{Recipe: p.Loaded.Name, RecipeDir: p.Dir, RecipeDigest: RecipeDigest(p.Dir), Game: p.Target.Record, Controller: p.Target.Controller, Started: time.Now().Format(time.RFC3339)}
	// Every entry and probe has its own cap; this bounds the whole run,
	// the connection and up to an hour of paused blockers included.
	rctx, cancel := context.WithTimeout(ctx, p.Plan.MaxDuration()+p.Plan.StartSettle+time.Hour)
	defer cancel()
	rctx, release := p.WatchStop(rctx)
	defer release()
	runner := NewRunner(p.Runtime, p.Target.Factory, o.StopOnBlocker, o.Log, o.Notify, p.Fallback)
	runner.SelfCalibrate = !o.NoSelfCalibrate && len(o.Entries) == 0
	// map3d legs start a model service per map on first use; the run ends them.
	runner.Map3D = map3d.NewPool(p.ModelPython)
	defer runner.Map3D.Close()
	// so does a combat block's detector
	runner.Sight = sight.NewPool(p.ModelPython)
	defer runner.Sight.Close()
	report, err := runner.RunPlan(rctx, p.Loaded, p.Plan, seq, EntryRuns(seq))
	if cause := context.Cause(rctx); stopkey.IsStopped(cause) {
		err = errors.Join(cause, err)
	}
	record.PlanReport, record.Ended = report, time.Now().Format(time.RFC3339)
	record.Model = p.Fallback.Record(ctx)
	return record, errors.Join(err, seq.WriteJSON("run.json", record), seq.Close())
}

// RecipeDigest is recipe.Hash of the recipe.json in dir, or "" when it
// cannot be read.
func RecipeDigest(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, recipe.ManifestFile))
	if err != nil {
		return ""
	}
	return recipe.Hash(raw)
}

// EntryRuns opens each pass of an entry under the run's own directory:
// entries/<NN>-<name>-<pass>.
func EntryRuns(seq *evidence.Run) func(int, string, int) (*evidence.Run, error) {
	return func(i int, name string, pass int) (*evidence.Run, error) {
		return evidence.Open(seq.Dir, "entries", fmt.Sprintf("%02d-%s-%d", i+1, name, pass))
	}
}

// CheckEntries refuses entries the recipe does not define, gives the
// entries without a cap of their own def, and returns the sum of the caps.
func CheckEntries(l *recipe.Loaded, entries []maaext.Entry, def time.Duration) (time.Duration, error) {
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

// NewRunner is the runner of a run: blocker notices go to log and notify;
// with stopOnBlocker the first unresolved blocker ends the run, otherwise
// it pauses until the screen changes. A fallback with a decider ranks
// AliceDecide's candidates and resolves blockers before the last resolver.
func NewRunner(rt maaext.Runtime, factory Factory, stopOnBlocker bool, log func(string, ...any), notify resolver.Notifier, fb *Fallback) *maaext.Runner {
	if log == nil {
		log = func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }
	}
	sinks := resolver.Notifiers{resolver.LogNotifier{Printf: log}}
	if notify != nil {
		sinks = append(sinks, notify)
	}
	runner := &maaext.Runner{Runtime: rt, NewController: factory, Notify: sinks}
	if fb != nil && fb.Off == "" {
		runner.Decider = fb.Decider
		runner.Resolvers.Resolvers = fb.Resolvers
	}
	if stopOnBlocker {
		runner.Resolvers.Last = resolver.Stop{}
	}
	return runner
}
