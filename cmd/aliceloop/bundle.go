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
	"time"
	"unsafe"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
	maaadb "github.com/MaaXYZ/maa-framework-go/v4/controller/adb"
	maawin32 "github.com/MaaXYZ/maa-framework-go/v4/controller/win32"

	"github.com/portwatcher/aliceloop/pkg/agent"
	"github.com/portwatcher/aliceloop/pkg/bridge/console"
	legacymaa "github.com/portwatcher/aliceloop/pkg/bridge/maa"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/bundle"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

const bundleUsage = "usage: aliceloop bundle check DIR | aliceloop bundle generate DIR | aliceloop bundle run DIR (--window TITLE [--native | --controller-url URL] | --adb SERIAL) [--entry NODE] [--evidence-root PATH] [--stop-on-blocker] [--timeout 10m]"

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
	controllerURL := fs.String("controller-url", "", "reuse the Windows connection retained by `aliceloop serve --keep-connected` at this loopback origin")
	serial := fs.String("adb", "", "Android target serial or host:port (Maa ADB controller)")
	entry := fs.String("entry", "", "node to post instead of the bundle's entry, such as one sub-stage")
	root := fs.String("evidence-root", "", "evidence root (default ~/.aliceloop/runs)")
	stop := fs.Bool("stop-on-blocker", false, "stop on the first unresolved blocker instead of pausing for the user")
	timeout := fs.Duration("timeout", 10*time.Minute, "wall-time cap for the run")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if (*window == "") == (*serial == "") || *controllerURL != "" && (*window == "" || *native) {
		return errors.New(bundleUsage)
	}
	l, err := bundle.Load(dir)
	if err != nil {
		return err
	}
	l.SetAndroid(*serial != "")
	if *entry != "" {
		if !slices.ContainsFunc(l.Nodes, func(n bundle.Node) bool { return n.Name == *entry }) {
			return fmt.Errorf("entry node %q is not defined", *entry)
		}
		l.Entry = *entry
	}
	if *root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		*root = filepath.Join(home, ".aliceloop", "runs")
	}
	rt := maaext.Runtime{RuntimeDir: c.RuntimeDir, LibraryPath: c.MAALibPath, ResourcePath: c.MAAResourcePath}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	runner := &maaext.Runner{Runtime: rt, NewController: targetController(c, rt, *window, *native, *controllerURL, *serial),
		Notify: resolver.LogNotifier{Printf: func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }}}
	if *stop {
		runner.Resolvers.Last = resolver.Stop{}
	}
	run, err := evidence.Open(*root, l.Name, evidence.NewRunID(time.Now()))
	if err != nil {
		return err
	}
	report, err := runner.Run(ctx, agent.RunSpec{Bundle: l, Run: run, Attempt: 1})
	err = errors.Join(err, run.WriteJSON("run.json", report), run.Close())
	fmt.Println("evidence:", run.Dir)
	if err != nil {
		return err
	}
	if !report.Success {
		return fmt.Errorf("run failed at %s (%s): %s", report.FailedNode, report.FailedKind, firstNonEmpty(report.FailedText, report.Error))
	}
	fmt.Println("run passed")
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

// ConsoleTarget is the target a retained console connection is bound to.
// The console reconnects (and Windows asks for permission again) when a
// run names any other target, so every bundle run sends exactly this one:
// the elevated helper's foreground clicks, in raw client pixels.
func consoleTarget(window string) recipe.Target {
	return recipe.Target{Driver: "win32", Platform: "windows", WindowTitle: window, InputMethod: 1}
}

func targetController(c config.Config, rt maaext.Runtime, window string, native bool, controllerURL, serial string) func(context.Context) (maa.CustomController, *maa.Controller, error) {
	return func(ctx context.Context) (maa.CustomController, *maa.Controller, error) {
		// Controllers need the loaded library; loading registers nothing.
		if err := rt.Load(); err != nil {
			return nil, nil, err
		}
		if controllerURL != "" {
			d := &console.Driver{URL: controllerURL, Target: consoleTarget(window), OnLog: func(s string) { fmt.Fprintln(os.Stderr, s) }}
			// The first capture may wait for Windows' permission prompt;
			// bounded primitives would cancel it and start another prompt.
			if err := d.Connect(ctx); err != nil {
				return nil, nil, err
			}
			if restored, err := win32.RestoreMinimized(window); err != nil {
				return nil, nil, err
			} else if restored {
				fmt.Fprintf(os.Stderr, "restored the minimized window %q for capture\n", window)
			}
			fmt.Fprintln(os.Stderr, "waiting for the console's target connection (approve the Windows permission prompt if one is shown)")
			if err := d.WaitConnected(ctx); err != nil {
				return nil, nil, err
			}
			// The console's helper refuses input while another window is in
			// front, and only a process that received the last input event
			// may change that: this process activates the game first.
			return &maaext.DriverController{Driver: &win32.Foreground{TargetDriver: d, Title: window}, Ctx: ctx}, nil, nil
		}
		if window != "" && native {
			return &maaext.DriverController{Driver: &win32.Driver{Title: window}, Ctx: ctx}, nil, nil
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
