package main

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"

	"github.com/portwatcher/aliceloop/pkg/bettergi"
)

const importUsage = "usage: aliceloop import bettergi --scripts DIR --out DIR [--map DIR] [--combat DIR]"

// importCommand converts another tool's community data into an AliceLoop
// attachment pack. It reads only local files and downloads nothing.
func importCommand(args []string) error {
	if len(args) == 0 || args[0] != "bettergi" {
		return errors.New(importUsage)
	}
	fs := flag.NewFlagSet("import bettergi", flag.ContinueOnError)
	scripts := fs.String("scripts", "", "bettergi-scripts-list checkout (repo/pathing, repo/combat)")
	mapDir := fs.String("map", "", "optional local BetterGI map directory; the image is referenced, never copied")
	combat := fs.String("combat", "", "combat strategy directory (default <scripts>/repo/combat)")
	out := fs.String("out", "", "pack directory to create (must not exist or be empty)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *scripts == "" || *out == "" || fs.NArg() > 0 {
		return errors.New(importUsage)
	}
	m, err := bettergi.Import(bettergi.Options{Scripts: *scripts, Map: *mapDir, Combat: *combat, Out: *out})
	if err != nil {
		return err
	}
	counts := map[string]int{}
	for _, r := range m.Routes {
		counts[r.Status]++
	}
	fmt.Printf("pack %s: %d routes (runnable %d, needs_data %d, engine_gap %d, out_of_frame %d, invalid %d), %d combat strategies, %d action nodes\nreport: %s\n",
		*out, len(m.Routes), counts[bettergi.Runnable], counts[string(bettergi.NeedsData)], counts[string(bettergi.EngineGap)],
		counts[string(bettergi.OutOfFrame)], counts[string(bettergi.Invalid)], len(m.Combat), len(m.ActionNodes), filepath.Join(*out, bettergi.ReportFile))
	return nil
}
