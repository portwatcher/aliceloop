package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"time"

	"github.com/portwatcher/aliceloop/internal/desktop"
	"github.com/portwatcher/aliceloop/internal/webui"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/deps"
	"github.com/portwatcher/aliceloop/pkg/update"
)

// releases is where updates come from; tests replace it.
var releases = update.Source{Token: update.Token}

// updateCommand is `aliceloop update [--check]`: report the newest
// release and, without --check, put it in place of exe. A console still
// running keeps the old version until it restarts.
func updateCommand(ctx context.Context, out io.Writer, args []string, exe string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	check := fs.Bool("check", false, "only report whether a newer release exists")
	if err := fs.Parse(args); err != nil {
		return err
	}
	fmt.Fprintf(out, "AliceLoop %s: looking for a newer release on GitHub\n", version)
	rel, newer, err := releases.Check(ctx, version)
	if err != nil {
		return err
	}
	switch {
	case !newer:
		fmt.Fprintf(out, "up to date: the latest release is %s (%s)\n", rel.Version, rel.URL)
		return nil
	case *check:
		fmt.Fprintf(out, "%s is available: %s\nrun `aliceloop update` to install it\n", rel.Version, rel.URL)
		return nil
	case update.Dev(version):
		return fmt.Errorf("%s is available, but this AliceLoop is built from source (%s) and does not replace itself: download it from %s", rel.Version, version, rel.URL)
	case rel.Binary == nil:
		return fmt.Errorf("release %s has no %s: download a build from %s", rel.Tag, update.BinaryName(rel.Version), rel.URL)
	}
	p := progressPrinter{out: out}
	err = releases.Install(ctx, rel, exe, func(stage, msg string, done, total int64) {
		if stage == "verify" {
			msg = "checking " + msg
		}
		p.print(deps.Progress{Stage: stage, Message: msg, Done: done, Total: total})
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "updated %s to %s; a console still running keeps %s until it restarts\n", exe, rel.Version, version)
	return nil
}

// runConsole is desktop and serve. The console may end itself after it
// installed an update; the new executable then starts with the same
// arguments (serve's without opening another browser tab: the old tab
// reloads itself).
func runConsole(ctx context.Context, args []string, c config.Config) error {
	serve := flag.NewFlagSet("serve", flag.ContinueOnError)
	port := serve.Int("port", desktop.DefaultPort, "local port")
	noBrowser := serve.Bool("no-browser", false, "do not open a browser")
	if args[0] == "serve" {
		if err := serve.Parse(args[1:]); err != nil {
			return err
		}
	}
	ctx, quit := context.WithCancel(ctx)
	defer quit()
	s := newConsole(ctx, c)
	var restart atomic.Bool
	exe, exeErr := update.Executable()
	if exeErr == nil {
		s.UseUpdates(webui.Updates{Version: version, Source: releases, Exe: exe, Restart: func() {
			restart.Store(true)
			quit()
		}})
		// A console a restart started can begin before the old process
		// has exited, when main's Cleanup cannot remove its executable yet.
		t := time.AfterFunc(15*time.Second, func() { update.Cleanup(exe) })
		defer t.Stop()
	}
	var err error
	if args[0] == "serve" {
		err = desktop.Serve(ctx, s, *port, !*noBrowser, os.Stdout)
	} else {
		err = desktop.Run(ctx, s, desktop.MyGo{}, os.Stdout)
	}
	if !restart.Load() {
		return err
	}
	again := args
	if args[0] == "serve" && !*noBrowser {
		again = append(append([]string{}, args...), "--no-browser")
	}
	return update.Relaunch(exe, again)
}
