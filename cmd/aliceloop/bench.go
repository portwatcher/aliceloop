package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bench"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/harness/maabackend"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

const benchUsage = "usage: aliceloop bench [--suite run|cook-dry|cook] [--scenario NAME]... [--seeds N] [--file bench/suite.json] [--out bench/results] [--baseline FILE] [--tolerance 0.1] [--provider NAME --budget-usd X]"

// benchFlags are the parsed arguments of `aliceloop bench`.
type benchFlags struct {
	suite, file, out, baseline, provider string
	scenarios                            []string
	seeds                                int
	tolerance, budget                    float64
}

func parseBench(args []string) (benchFlags, error) {
	var f benchFlags
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	fs.StringVar(&f.suite, "suite", bench.SuiteRun, "run (the engine on every scenario), cook-dry (the dry run's scripted cook) or cook (a real model; needs --provider and --budget-usd)")
	fs.Func("scenario", "run only this scenario (repeatable)", func(v string) error {
		f.scenarios = append(f.scenarios, v)
		return nil
	})
	fs.IntVar(&f.seeds, "seeds", 0, "seeds 1..N for every scenario instead of the suite's")
	fs.StringVar(&f.file, "file", bench.SuiteFile, "the scenario file")
	fs.StringVar(&f.out, "out", filepath.Join("bench", "results"), "where results and evidence go")
	fs.StringVar(&f.baseline, "baseline", "", "a results file to compare with; a pass rate below it minus --tolerance fails")
	fs.Float64Var(&f.tolerance, "tolerance", 0.1, "how far a pass rate may drop below the baseline's")
	fs.StringVar(&f.provider, "provider", "", "the cook suite's provider profile (config.yaml's providers)")
	fs.Float64Var(&f.budget, "budget-usd", 0, "the cook suite's spend ceiling across all its cooks")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return f, err
	}
	switch {
	case len(pos) > 0:
		return f, errors.New(benchUsage)
	case f.suite != bench.SuiteRun && f.suite != bench.SuiteCookDry && f.suite != bench.SuiteCook:
		return f, fmt.Errorf("--suite is run, cook-dry or cook, not %q", f.suite)
	case f.suite == bench.SuiteCook && (f.provider == "" || f.budget <= 0):
		return f, errors.New("the cook suite calls a paid model: pass --provider NAME and --budget-usd X")
	case f.suite != bench.SuiteCook && (f.provider != "" || f.budget != 0):
		return f, errors.New("--provider and --budget-usd belong to --suite cook")
	case f.seeds < 0 || f.seeds > 100:
		return f, errors.New("--seeds must be within 1..100")
	case f.tolerance < 0 || f.tolerance > 1:
		return f, errors.New("--tolerance must be within 0..1")
	}
	return f, nil
}

// benchCommand runs the simulator bench (docs/bench.md). A missing
// runtime or font exits 2; a regression or an expected failure that
// passed exits 1.
func benchCommand(ctx context.Context, args []string, c config.Config, out io.Writer) error {
	f, err := parseBench(args)
	if err != nil {
		return err
	}
	suite, err := bench.LoadSuite(f.file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w (run from the repository, or pass --file)", err)
		}
		return err
	}
	scenarios, err := suite.Select(f.suite, f.scenarios)
	if err != nil {
		return err
	}
	var base *bench.Results
	if f.baseline != "" {
		if base, err = bench.ReadResults(f.baseline); err != nil {
			return err
		}
	}
	rt := maaext.Runtime{RuntimeDir: c.RuntimeDir, LibraryPath: c.MAALibPath, ResourcePath: c.MAAResourcePath}
	face, err := bench.Prerequisites(rt, os.Getenv("ALICELOOP_TEST_CJK_FONT"))
	if err != nil {
		return exitCode{code: 2, err: err}
	}
	o := bench.Options{Suite: f.suite, SuiteFile: f.file, Digest: suite.Digest, Seeds: f.seeds, Out: f.out, Runtime: rt, Face: face, Version: version,
		Log: func(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) }}
	if f.suite == bench.SuiteCook {
		if o.Cook, err = benchModel(c, f); err != nil {
			return err
		}
	}
	r, path, err := bench.Run(ctx, o, scenarios)
	if err != nil {
		return err
	}
	cmp := bench.Compare(base, r, f.tolerance)
	cmp.Markdown(out, r)
	fmt.Fprintf(out, "\nresults: %s (commit %s on %s/%s, Maa %s)\n", path, r.Tool.ShortCommit(), r.Host.OS, r.Host.Arch, r.Maa)
	if len(cmp.Failures) > 0 {
		return fmt.Errorf("bench failed:\n  %s", strings.Join(cmp.Failures, "\n  "))
	}
	return nil
}

// benchModel is the cook suite's model and its one ledger, whose ceiling
// is --budget-usd across every cook of the suite.
func benchModel(c config.Config, f benchFlags) (bench.CookModel, error) {
	model, err := maabackend.Model(c)
	if err != nil {
		return bench.CookModel{}, err
	}
	if _, _, err := maabackend.Quote(c); err != nil {
		return bench.CookModel{}, err
	}
	if err := os.MkdirAll(f.out, 0o755); err != nil {
		return bench.CookModel{}, err
	}
	ledger := filepath.Join(f.out, "cook-spend-"+time.Now().UTC().Format("20060102T150405Z")+".json")
	guard, err := spend.Open(ledger, f.budget, maabackend.Rates(c)...)
	if err != nil {
		return bench.CookModel{}, err
	}
	caps := harness.DefaultCaps()
	caps.BudgetUSD = f.budget
	return bench.CookModel{Model: model, Name: profileName(c) + " " + model.Name(), Guard: guard, Caps: caps}, nil
}

// exitCode is an error with its own exit status.
type exitCode struct {
	code int
	err  error
}

func (e exitCode) Error() string { return e.err.Error() }
func (e exitCode) Unwrap() error { return e.err }
