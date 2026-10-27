package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unsafe"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
	maaadb "github.com/MaaXYZ/maa-framework-go/v4/controller/adb"
	maawin32 "github.com/MaaXYZ/maa-framework-go/v4/controller/win32"

	"github.com/portwatcher/aliceloop/pkg/agent"
	legacymaa "github.com/portwatcher/aliceloop/pkg/bridge/maa"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/bundle"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

const bundleUsage = "usage: aliceloop bundle check DIR | aliceloop bundle generate DIR | aliceloop bundle run DIR (--window TITLE [--native] | --adb SERIAL) [--entry NODE[:TIMEOUT]]... [--evidence-root PATH] [--stop-on-blocker] [--timeout 10m] [--queue DIR]"

// bundleCommand checks or runs a compiled bundle through Maa's Tasker. A run
// makes no model calls: AliceDecide with several eligible candidates fails
// into the resolver chain instead.
func bundleCommand(ctx context.Context, args []string, c config.Config) error {
	if len(args) < 2 {
		return errors.New(bundleUsage)
	}
	switch args[0] {
	case "check":
		l, err := bundle.Load(args[1])
		if err != nil {
			return err
		}
		fmt.Printf("bundle %s (%s): %d nodes, %d screens, %d attachments, entry %s\npipeline: %s\n", l.Name, l.Game, len(l.Nodes), len(l.Screens), len(l.Attachments), l.Entry,
			filepath.Join(l.Dir, "pipeline", l.Name+".json"))
		return nil
	case "generate":
		return bundleGenerate(args[1])
	case "run":
		return bundleRun(ctx, args[1], args[2:], c)
	}
	return errors.New(bundleUsage)
}

func bundleRun(ctx context.Context, dir string, args []string, c config.Config) error {
	fs := flag.NewFlagSet("bundle run", flag.ContinueOnError)
	window := fs.String("window", "", "Windows target window title (Maa Win32 controller)")
	native := fs.Bool("native", false, "use AliceLoop's own Win32 driver, including the elevated helper, behind a custom controller")
	serial := fs.String("adb", "", "Android target serial or host:port (Maa ADB controller)")
	var entries entryFlag
	fs.Var(&entries, "entry", "node to post instead of the bundle's entry, as NAME[:TIMEOUT]; repeated, the entries run in order through one connection")
	root := fs.String("evidence-root", "", "evidence root (default ~/.aliceloop/runs)")
	stop := fs.Bool("stop-on-blocker", false, "stop on the first unresolved blocker instead of pausing for the user")
	timeout := fs.Duration("timeout", 10*time.Minute, "wall-time cap of each entry without one of its own")
	queue := fs.String("queue", "", "after the --entry sequence, keep the controller connected and run the request files posted to this directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if (*window == "") == (*serial == "") {
		return errors.New(bundleUsage)
	}
	load := func() (*bundle.Loaded, error) {
		l, err := bundle.Load(dir)
		if err == nil {
			l.SetAndroid(*serial != "")
		}
		return l, err
	}
	l, err := load()
	if err != nil {
		return err
	}
	if len(entries) == 0 && *queue == "" {
		entries = entryFlag{{Name: l.Entry}}
	}
	total, err := checkEntries(l, entries, *timeout)
	if err != nil {
		return err
	}
	if *root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		*root = filepath.Join(home, ".aliceloop", "runs")
	}
	rt := maaext.Runtime{RuntimeDir: c.RuntimeDir, LibraryPath: c.MAALibPath, ResourcePath: c.MAAResourcePath}
	factory := targetController(c, rt, *window, *native, *serial)
	if *queue != "" {
		return serveQueue(ctx, queueSetup{Dir: *queue, Root: *root, Timeout: *timeout, StopOnBlocker: *stop,
			Runtime: rt, Load: load, Factory: factory}, l, entries)
	}
	// The whole sequence, the controller connection included, ends with
	// the sum of its entries' caps.
	ctx, cancel := context.WithTimeout(ctx, total)
	defer cancel()
	reports, err := newBundleRunner(rt, factory, *stop).RunSequence(ctx, l, entries, evidenceRuns(*root, l.Name))
	if err = printSequence(entries, reports, err); err != nil {
		return err
	}
	fmt.Println("run passed")
	return nil
}

// checkEntries refuses entries the bundle does not define, gives the
// entries without a cap of their own def, and returns the sum of the caps.
func checkEntries(l *bundle.Loaded, entries []maaext.Entry, def time.Duration) (time.Duration, error) {
	var total time.Duration
	for i := range entries {
		name := entries[i].Name
		if !slices.ContainsFunc(l.Nodes, func(n bundle.Node) bool { return n.Name == name }) {
			return 0, fmt.Errorf("entry node %q is not defined", name)
		}
		if entries[i].Timeout <= 0 {
			entries[i].Timeout = def
		}
		total += entries[i].Timeout
	}
	return total, nil
}

func newBundleRunner(rt maaext.Runtime, factory func(context.Context) (maa.CustomController, *maa.Controller, error), stopOnBlocker bool) *maaext.Runner {
	runner := &maaext.Runner{Runtime: rt, NewController: factory,
		Notify: resolver.LogNotifier{Printf: func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }}}
	if stopOnBlocker {
		runner.Resolvers.Last = resolver.Stop{}
	}
	return runner
}

// evidenceRuns opens one evidence run per entry under root.
func evidenceRuns(root, name string) func(string) (*evidence.Run, error) {
	return func(string) (*evidence.Run, error) {
		return evidence.Open(root, name, evidence.NewRunID(time.Now()))
	}
}

// printSequence prints each entry's evidence directory and returns err
// joined with the failure of the entry that failed.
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

// bundleGenerate rewrites pipeline/<name>.json from a hand-edited
// aliceloop.json after validating it; Load refuses a stale pipeline.
func bundleGenerate(dir string) error {
	raw, err := os.ReadFile(filepath.Join(dir, bundle.ManifestFile))
	if err != nil {
		return err
	}
	var b bundle.Bundle
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&b); err != nil {
		return fmt.Errorf("%s: %w", bundle.ManifestFile, err)
	}
	if err := b.Write(dir); err != nil {
		return err
	}
	fmt.Println("pipeline:", filepath.Join(dir, "pipeline", b.Name+".json"))
	return nil
}

// targetController picks the controller for the target: Maa's own Win32
// or ADB controller, or with native AliceLoop's Win32 driver (the elevated
// helper included) behind DriverController.
func targetController(c config.Config, rt maaext.Runtime, window string, native bool, serial string) func(context.Context) (maa.CustomController, *maa.Controller, error) {
	return func(ctx context.Context) (maa.CustomController, *maa.Controller, error) {
		// Controllers need the loaded library; loading registers nothing.
		if err := rt.Load(); err != nil {
			return nil, nil, err
		}
		if window != "" && native {
			// InputMethod 1 sends foreground clicks (the cursor moved, a
			// real button event) through the elevated helper; the default
			// posts window messages, which a game ignores (Genshin,
			// 2026-10-28: C opened the menu, the tab clicks did nothing).
			return &maaext.DriverController{Driver: &win32.Driver{Title: window, InputMethod: 1}, Ctx: ctx}, nil, nil
		}
		if window != "" {
			hwnd, err := win32.FindWindow(window)
			if err != nil {
				return nil, nil, err
			}
			ctrl, err := maa.NewWin32Controller(*(*unsafe.Pointer)(unsafe.Pointer(&hwnd)), maawin32.ScreencapPrintWindow, maawin32.InputPostMessage, maawin32.InputPostMessage)
			return nil, ctrl, err
		}
		adbPath, err := exec.LookPath(c.ADBPath)
		if err != nil {
			return nil, nil, err
		}
		lib, err := legacymaa.FindLibrary(c.RuntimeDir, c.MAALibPath)
		if err != nil {
			return nil, nil, err
		}
		agentPath := filepath.Join(filepath.Dir(filepath.Dir(lib)), "share", "MaaAgentBinary")
		ctrl, err := maa.NewAdbController(adbPath, serial, maaadb.ScreencapDefault, maaadb.InputDefault, "{}", agentPath)
		return nil, ctrl, err
	}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
