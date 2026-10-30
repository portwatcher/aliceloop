package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/harness/maabackend"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

const buildUsage = "usage: aliceloop build RECIPE_DIR [--task FILE] [--game PATH] [--resume [--session ID]] [--budget-usd 5] [--max-tool-calls 200] [--max-inputs 60] [--timeout 2h] [--max-output-tokens 8192] [--image-long-side 1280] [--spend-ledger PATH] [--answers FILE] [--adb SERIAL] | aliceloop build --dry-run [RECIPE_DIR]"

// buildRecipe runs the recipe build harness (docs/harness.md). It calls the
// configured model, launches the game and sends it input, all under caps.
func buildRecipe(ctx context.Context, args []string, c config.Config) error {
	dir := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		dir, args = args[0], args[1:]
	}
	defaults := harness.DefaultCaps()
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	task := fs.String("task", "", "task book: a text file describing what the recipe should do")
	game := fs.String("game", "", "the game's executable; answers ask_exe_dir")
	resume := fs.Bool("resume", false, "continue the newest build session of this recipe (or --session)")
	session := fs.String("session", "", "with --resume, the session id to continue")
	// The flag beats budget_usd from the environment or config.yaml.
	if c.BudgetUSD > 0 {
		defaults.BudgetUSD = c.BudgetUSD
	}
	budget := fs.Float64("budget-usd", defaults.BudgetUSD, "dollars this session may spend on model requests, across resumes (default: budget_usd, else 5)")
	maxCalls := fs.Int("max-tool-calls", defaults.MaxToolCalls, "tool calls over the session's life")
	maxInputs := fs.Int("max-inputs", defaults.MaxInputs, "exploration inputs (click, key, scroll, key_hold) over the session's life")
	timeout := fs.Duration("timeout", defaults.Timeout, "wall time of this invocation")
	maxOut := fs.Int("max-output-tokens", defaults.MaxOutputTokens, "output tokens per model response, reasoning included")
	longSide := fs.Int("image-long-side", defaults.ImageLongSide, "long side of the image copies the model sees")
	ledger := fs.String("spend-ledger", "", "a shared spend ledger whose cumulative ceiling is --budget-usd (default: the session's own ledger)")
	answers := fs.String("answers", "", "a JSON file answering questions instead of the terminal")
	serial := fs.String("adb", "", "build for an Android device through Maa's ADB controller")
	root := fs.String("root", filepath.Join(config.HomeDir(), "builds"), "where build sessions are kept")
	dryRun := fs.Bool("dry-run", false, "build the simulator's menu chain with a scripted model at $0 (needs the Maa runtime)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New(buildUsage)
	}
	caps := harness.Caps{BudgetUSD: *budget, MaxToolCalls: *maxCalls, MaxInputs: *maxInputs, Timeout: *timeout, MaxOutputTokens: *maxOut, ImageLongSide: *longSide}
	if err := caps.Validate(); err != nil {
		return err
	}
	rt := maaext.Runtime{RuntimeDir: c.RuntimeDir, LibraryPath: c.MAALibPath, ResourcePath: c.MAAResourcePath}
	if *dryRun {
		return dryRunBuild(ctx, dir, caps, rt)
	}
	if dir == "" {
		return errors.New(buildUsage)
	}
	o := harness.Options{Root: *root, RecipeDir: dir, Caps: caps, Out: os.Stdout, Launcher: harness.ExecLauncher{},
		Games: &harness.GameStore{Path: filepath.Join(config.HomeDir(), "games.json")}}
	if *resume {
		var err error
		if o.Resume, err = resumeDir(*root, dir, *session); err != nil {
			return err
		}
	} else if *task != "" {
		b, err := os.ReadFile(*task)
		if err != nil {
			return err
		}
		o.TaskBook = string(b)
	}
	model, err := maabackend.Model(c)
	if err != nil {
		return err
	}
	if _, _, err := maabackend.Quote(c); err != nil {
		return err
	}
	o.Model = model
	if o.Clarifier, err = buildClarifier(*answers, *game); err != nil {
		return err
	}
	if *ledger != "" {
		if o.Guard, err = spend.Open(*ledger, *budget, maabackend.Rates(c)...); err != nil {
			return err
		}
	} else {
		o.OpenGuard = harness.SessionLedger(*budget, maabackend.Rates(c)...)
	}
	backend := &maabackend.Backend{Runtime: rt, NewController: maabackend.LiveController(c, rt, *serial)}
	defer backend.Close()
	o.Backend = backend
	over := "over " + c.BaseURL
	if c.AgentProvider() {
		over = "through its CLI (the subscription is the cost; the ledger meters nothing)"
	}
	fmt.Printf("aliceloop build: model %s %s, caps $%.2f, %d tool calls, %d inputs, %s. It launches the game and sends it input; Ctrl-C stops and --resume continues.\n",
		model.Name(), over, caps.BudgetUSD, caps.MaxToolCalls, caps.MaxInputs, caps.Timeout)
	return runBuild(ctx, o)
}

func runBuild(ctx context.Context, o harness.Options) error {
	b, err := harness.Open(o)
	if err != nil {
		return err
	}
	defer b.Close()
	status, err := b.Run(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("build.json: %s\n", filepath.Join(b.S.RecipeDir, "build.json"))
	if status != harness.StatusVerified {
		_, capName, reason := b.Status()
		return fmt.Errorf("build ended %s%s: %s (session %s; --resume continues)", status, map[bool]string{true: " (" + capName + ")"}[capName != ""], reason, b.S.ID)
	}
	return nil
}

func resumeDir(root, dir, session string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	name := filepath.Base(abs)
	if session != "" {
		return filepath.Join(root, name, session), nil
	}
	return harness.LatestSession(root, name)
}

// presetPath answers path questions (the game's executable) with --game
// and passes every other question on.
type presetPath struct {
	path string
	next clarify.Clarifier
}

func (p presetPath) Ask(ctx context.Context, req clarify.Request) ([]clarify.Answer, error) {
	var rest []clarify.Question
	var out []clarify.Answer
	for _, q := range req.Questions {
		if q.Kind == clarify.KindPath {
			out = append(out, clarify.Answer{ID: q.ID, Text: p.path})
		} else {
			rest = append(rest, q)
		}
	}
	if len(rest) > 0 {
		if p.next == nil {
			return nil, errors.New("no user is reachable")
		}
		more, err := p.next.Ask(ctx, clarify.Request{Round: req.Round, Reason: req.Reason, Questions: rest})
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return clarify.Normalize(req, out), nil
}

func buildClarifier(answers, game string) (clarify.Clarifier, error) {
	var c clarify.Clarifier
	switch {
	case answers != "":
		b, err := os.ReadFile(answers)
		if err != nil {
			return nil, err
		}
		m, err := clarify.ParseAnswers(b)
		if err != nil {
			return nil, err
		}
		c = clarify.Scripted{Answers: m}
	case clarify.IsTerminal(os.Stdin):
		c = &clarify.Console{In: os.Stdin, Out: os.Stdout}
	}
	if game != "" {
		abs, err := filepath.Abs(game)
		if err != nil {
			return nil, err
		}
		return presetPath{path: abs, next: c}, nil
	}
	return c, nil
}

// dryRunBuild builds the simulator's menu chain with the scripted model on
// a loopback server, a temporary ledger and Maa's OCR: the whole loop at $0.
func dryRunBuild(ctx context.Context, dir string, caps harness.Caps, rt maaext.Runtime) error {
	o, done, err := maabackend.DryRun(rt, dir, "", caps)
	if err != nil {
		return err
	}
	defer done()
	o.Out = os.Stdout
	fmt.Printf("aliceloop build --dry-run: a scripted model on %s builds the simulator's menu chain in %s.\nSpend below is simulated: the fixture reports token counts from the request size, priced as gpt-6-astra on a temporary ledger with a $%.0f cap; nothing is billed.\n", o.Model.(harness.Endpoint).BaseURL, o.RecipeDir, o.Caps.BudgetUSD)
	return runBuild(ctx, o)
}
