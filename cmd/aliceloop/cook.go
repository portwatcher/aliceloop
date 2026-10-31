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

	"github.com/portwatcher/aliceloop/internal/cooktui"
	"github.com/portwatcher/aliceloop/internal/desktop"
	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/harness/maabackend"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

const cookUsage = "usage: aliceloop cook [RECIPE_DIR] [--provider NAME] [--task FILE | --prompt TEXT] [--attach PATH|RUN_ID]... [--game PATH] [--resume [--session ID]] [--budget-usd 5] [--max-tool-calls 200] [--max-inputs 60] [--timeout 2h] [--max-output-tokens 8192] [--image-long-side 1280] [--spend-ledger PATH] [--answers FILE] [--adb SERIAL] | aliceloop cook --dry-run [RECIPE_DIR]"

// cookFlags are the parsed arguments of `aliceloop cook`.
type cookFlags struct {
	dir, task, prompt, game       string
	provider                      string
	attach                        []string
	session, ledger, answers, adb string
	root                          string
	resume, dryRun, legacyResume  bool
	caps                          harness.Caps
}

func parseCook(args []string, c config.Config) (cookFlags, error) {
	var f cookFlags
	defaults := harness.DefaultCaps()
	// The flag beats budget_usd from the environment or config.yaml.
	if c.BudgetUSD > 0 {
		defaults.BudgetUSD = c.BudgetUSD
	}
	fs := flag.NewFlagSet("cook", flag.ContinueOnError)
	fs.StringVar(&f.provider, "provider", "", "the provider profile to cook with, instead of active (config.yaml's providers)")
	fs.StringVar(&f.task, "task", "", "a text file describing what the recipe should do")
	fs.StringVar(&f.prompt, "prompt", "", "what the recipe should do, inline (instead of --task)")
	fs.Func("attach", "attach a file, typed by what it is: a recipe (directory, .zip or installed name) to derive from, a run's evidence (its directory or run id) to revise from, a .md/.txt task text, a reference image, the game's .exe, or a file for the recipe (repeatable)", func(v string) error {
		f.attach = append(f.attach, v)
		return nil
	})
	fs.StringVar(&f.game, "game", "", "the game's executable; answers ask_exe_dir")
	fs.BoolVar(&f.resume, "resume", false, "continue the newest cook session of this recipe (or --session)")
	fs.StringVar(&f.session, "session", "", "with --resume, the session id to continue")
	fs.Float64Var(&f.caps.BudgetUSD, "budget-usd", defaults.BudgetUSD, "dollars this session may spend on model requests, across resumes (default: budget_usd, else 5)")
	fs.IntVar(&f.caps.MaxToolCalls, "max-tool-calls", defaults.MaxToolCalls, "tool calls over the session's life")
	fs.IntVar(&f.caps.MaxInputs, "max-inputs", defaults.MaxInputs, "exploration inputs (click, key, scroll, key_hold) over the session's life")
	fs.DurationVar(&f.caps.Timeout, "timeout", defaults.Timeout, "wall time of this invocation")
	fs.IntVar(&f.caps.MaxOutputTokens, "max-output-tokens", defaults.MaxOutputTokens, "output tokens per model response, reasoning included")
	fs.IntVar(&f.caps.ImageLongSide, "image-long-side", defaults.ImageLongSide, "long side of the image copies the model sees")
	fs.StringVar(&f.ledger, "spend-ledger", "", "a shared spend ledger whose cumulative ceiling is --budget-usd (default: the session's own ledger)")
	fs.StringVar(&f.answers, "answers", "", "a JSON file answering questions instead of the terminal")
	fs.StringVar(&f.adb, "adb", "", "cook for an Android device through Maa's ADB controller")
	fs.StringVar(&f.root, "root", filepath.Join(config.HomeDir(), "cooks"), "where cook sessions are kept")
	fs.BoolVar(&f.dryRun, "dry-run", false, "cook the simulator's menu chain with a scripted model at $0 (needs the Maa runtime)")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return f, err
	}
	if len(pos) > 1 {
		return f, errors.New(cookUsage)
	}
	if len(pos) == 1 {
		f.dir = pos[0]
	}
	switch {
	case f.task != "" && f.prompt != "":
		return f, errors.New("--task and --prompt both give the task: pass one")
	case f.resume && len(f.attach) > 0:
		return f, errors.New("--attach belongs to a new cook; --resume continues a session with what it had")
	case f.session != "" && !f.resume:
		return f, errors.New("--session needs --resume")
	case f.dryRun && (len(f.attach) > 0 || f.task != "" || f.prompt != "" || f.resume):
		return f, errors.New("--dry-run follows a fixed script on the simulator: it takes no --task, --prompt, --attach or --resume")
	}
	// Sessions of `aliceloop build` live under ~/.aliceloop/builds.
	f.legacyResume = f.root == filepath.Join(config.HomeDir(), "cooks")
	return f, f.caps.Validate()
}

// cookRecipe runs the recipe cook harness (docs/harness.md). It calls the
// configured model, launches the game and sends it input, all under caps.
func cookRecipe(ctx context.Context, args []string, c config.Config) error {
	f, err := parseCook(args, c)
	if err != nil {
		return err
	}
	rt := maaext.Runtime{RuntimeDir: c.RuntimeDir, LibraryPath: c.MAALibPath, ResourcePath: c.MAAResourcePath}
	interactive := f.answers == "" && cooktui.IsTerminal(os.Stdin, os.Stdout)
	if f.dryRun {
		return dryRunCook(ctx, f, rt, interactive)
	}
	if f.dir == "" {
		f.dir = "."
	}
	dir, err := filepath.Abs(f.dir)
	if err != nil {
		return err
	}
	name, err := harness.RecipeName(dir)
	if err != nil {
		return err
	}
	task := f.prompt
	if f.task != "" {
		b, err := os.ReadFile(f.task)
		if err != nil {
			return err
		}
		task = string(b)
	}
	state, resume := "resume", ""
	if f.resume {
		roots := []string{f.root}
		if f.legacyResume {
			roots = append(roots, filepath.Join(config.HomeDir(), "builds"))
		}
		if resume, err = harness.ResumeDir(roots, dir, f.session); err != nil {
			return err
		}
	}
	atts, err := attachAll(f.attach)
	if err != nil {
		return err
	}
	if !f.resume {
		if state, err = harness.CheckRecipeDir(dir, hasRecipe(atts)); err != nil {
			return err
		}
	}
	model, err := maabackend.Model(c)
	if err != nil {
		return err
	}
	if _, _, err := maabackend.Quote(c); err != nil {
		return err
	}
	if interactive && strings.TrimSpace(task) == "" && !f.resume && !hasKind(atts, harness.AttachText) {
		return cookInteractive(ctx, f, c, rt, model, dir, name, state, atts)
	}
	o, release, err := f.options(c, rt, model, dir, task, atts, f.caps.BudgetUSD)
	if err != nil {
		return err
	}
	defer release()
	o.Resume, o.Out = resume, os.Stdout
	if o.Clarifier, err = cookClarifier(f.answers, f.game); err != nil {
		return err
	}
	cookBanner(os.Stdout, model, c, o)
	return cookOutcome(cook(ctx, o))
}

// options are the harness options of a real cook, without Out, Observe and
// Clarifier; release closes the backend.
func (f cookFlags) options(c config.Config, rt maaext.Runtime, model harness.Model, dir, task string, atts []harness.Attachment, budget float64) (harness.Options, func(), error) {
	caps := f.caps
	caps.BudgetUSD = budget
	o := harness.Options{Root: f.root, RecipeDir: dir, TaskBook: task, Attachments: atts, Library: library(), Caps: caps, Model: model,
		Launcher: harness.ExecLauncher{}, Games: &harness.GameStore{Path: games().Path}}
	if f.ledger != "" {
		g, err := spend.Open(f.ledger, budget, maabackend.Rates(c)...)
		if err != nil {
			return o, nil, err
		}
		o.Guard = g
	} else {
		o.OpenGuard = harness.SessionLedger(budget, maabackend.Rates(c)...)
	}
	backend := &maabackend.Backend{Runtime: rt, NewController: maabackend.LiveController(c, rt, f.adb)}
	o.Backend = backend
	return o, func() { backend.Close() }, nil
}

func cookBanner(w io.Writer, model harness.Model, c config.Config, o harness.Options) {
	from := ""
	for _, a := range o.Attachments {
		switch a.Kind {
		case harness.AttachRecipe:
			from += " Deriving from " + a.Name + "."
		case harness.AttachRun:
			from += " Revising from run " + a.Name + revisedAt(a) + "."
		}
	}
	fmt.Fprintf(w, "aliceloop cook: profile %s, model %s %s, caps $%.2f, %d tool calls, %d inputs, %s.%s It launches the game and sends it input; Ctrl-C stops and --resume continues.\n",
		profileName(c), model.Name(), modelRoute(c), o.Caps.BudgetUSD, o.Caps.MaxToolCalls, o.Caps.MaxInputs, o.Caps.Timeout, from)
}

// profileName is the provider profile in use; a Config built in code,
// not parsed, has none and is the default one.
func profileName(c config.Config) string {
	if c.Profile == "" {
		return config.DefaultProfile
	}
	return c.Profile
}

// modelRoute says how the model is reached: an endpoint, or a coding
// agent's CLI whose subscription is the cost.
func modelRoute(c config.Config) string {
	if c.AgentProvider() {
		return "through its CLI (the subscription is the cost; the ledger meters nothing)"
	}
	return "over " + c.BaseURL
}

// cook opens the session, runs it to its end and says how it ended.
func cook(ctx context.Context, o harness.Options) (cooktui.Result, error) {
	b, err := harness.Open(o)
	if err != nil {
		return cooktui.Result{}, err
	}
	defer b.Close()
	status, err := b.Run(ctx)
	_, capName, reason := b.Status()
	return cooktui.Result{Status: status, Cap: capName, Reason: reason, Session: b.S.ID, SessionDir: b.Dir, RecipeDir: b.S.RecipeDir}, err
}

// cookOutcome prints where the record is and fails unless verified.
func cookOutcome(r cooktui.Result, err error) error {
	if err != nil {
		return err
	}
	fmt.Printf("%s: %s\n", harness.RecordFile, filepath.Join(r.RecipeDir, harness.RecordFile))
	return cookEnded(r)
}

func cookEnded(r cooktui.Result) error {
	if r.Status == harness.StatusVerified {
		return nil
	}
	capName := ""
	if r.Cap != "" {
		capName = " (" + r.Cap + ")"
	}
	return fmt.Errorf("cook ended %s%s: %s (session %s; --resume continues)", r.Status, capName, r.Reason, r.Session)
}

// cookInteractive asks for the task, the base, the game and the budget on
// the terminal, then runs the cook there (internal/cooktui).
func cookInteractive(ctx context.Context, f cookFlags, c config.Config, rt maaext.Runtime, model harness.Model, dir, name, state string, atts []harness.Attachment) error {
	caps := f.caps
	cfg := cooktui.Config{Dir: dir, Name: name, State: state, Attachments: atts, Game: f.game, BudgetUSD: caps.BudgetUSD,
		CapsLine: fmt.Sprintf("%d tool calls, %d inputs, %s", caps.MaxToolCalls, caps.MaxInputs, caps.Timeout), Caps: caps.View(),
		Model: model.Name() + " " + modelRoute(c) + " (profile " + profileName(c) + ")", Unmetered: c.AgentProvider(), Attach: attacher().Attach,
		Installed:  installedOrRun,
		Remembered: func(base string) (string, string) { return rememberedExe(dir, base) }}
	cfg.Run = func(ctx context.Context, p cooktui.Plan, h cooktui.Hooks) (cooktui.Result, error) {
		o, release, err := f.options(c, rt, model, dir, p.Task, p.Attachments, p.BudgetUSD)
		if err != nil {
			return cooktui.Result{}, err
		}
		defer release()
		o.Out, o.Observe, o.Clarifier = h.Out, h.Observe, h.Clarifier
		cookBanner(h.Out, model, c, o)
		return cook(ctx, o)
	}
	return runFlow(ctx, cfg)
}

// runFlow shows the interactive flow. The desktop build of aliceloop.exe,
// typed into cmd or PowerShell, shares the shell's console while the shell
// takes its prompt back, so the flow opens a console window of its own.
func runFlow(ctx context.Context, cfg cooktui.Config) error {
	if desktop.SharedConsole() {
		fmt.Println("aliceloop cook: this is the desktop build, which the shell does not wait for; the interactive cook opens in its own console window.")
		done, err := desktop.OwnConsole()
		if err != nil {
			return fmt.Errorf("open a console window: %w (pass --prompt or --task to cook without one)", err)
		}
		defer done()
	}
	return interactiveOutcome(cooktui.Run(ctx, cfg, os.Stdin, os.Stdout))
}

func interactiveOutcome(r cooktui.Result, err error) error {
	switch {
	case errors.Is(err, cooktui.ErrCancelled):
		return nil
	case err != nil:
		return err
	}
	return cookEnded(r)
}

// revisedAt says where an attached run failed: " (failed at <entry>/<node>)",
// " (passed)", or "" when its record cannot be read.
func revisedAt(a harness.Attachment) string {
	r, err := harness.ReadRun(a.Path)
	f := r.Stop()
	switch {
	case err != nil:
		return ""
	case r.Passed:
		return " (passed)"
	case f == nil:
		return " (failed: " + r.Error + ")"
	case f.Entry == "":
		return " (failed at the start check)"
	case f.Node == "":
		return " (failed at " + f.Entry + ")"
	}
	return " (failed at " + f.Entry + "/" + f.Node + ")"
}

// attacher types the files given to a cook: installed recipes by name and
// runs by id under ~/.aliceloop/runs.
func attacher() harness.Attacher {
	return harness.Attacher{Library: library(), RunsRoot: filepath.Join(config.HomeDir(), "runs")}
}

// attachAll types the --attach paths.
func attachAll(paths []string) ([]harness.Attachment, error) {
	var out []harness.Attachment
	for _, p := range paths {
		a, err := attacher().Attach(p)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// installedOrRun says whether a pasted bare word is an installed recipe's
// name or a run id.
func installedOrRun(name string) bool {
	at := attacher()
	if _, ok := at.Library.Dir(name); ok {
		return true
	}
	_, err := harness.FindRun(at.RunsRoot, name)
	return err == nil
}

func hasRecipe(atts []harness.Attachment) bool { return hasKind(atts, harness.AttachRecipe) }

func hasKind(atts []harness.Attachment, kind string) bool {
	for _, a := range atts {
		if a.Kind == kind {
			return true
		}
	}
	return false
}

// rememberedExe is the executable games.json holds for the game of the
// base recipe, or of the recipe in dir when there is no base.
func rememberedExe(dir, base string) (string, string) {
	src := dir
	if base != "" {
		d, cleanup, err := recipe.Resolve(base, library())
		if err != nil {
			return "", ""
		}
		defer cleanup()
		src = d
	}
	l, err := recipe.Load(src)
	if err != nil || l.Game.ID == "" {
		return "", ""
	}
	exe, err := games().Remembered(l.Game.ID)
	if err != nil || exe == "" {
		return "", ""
	}
	return l.Game.ID, exe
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

func cookClarifier(answers, game string) (clarify.Clarifier, error) {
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

// dryRunCook cooks the simulator's menu chain with the scripted model on a
// loopback server, a temporary ledger and Maa's OCR: the whole loop at $0.
// On a terminal it goes through the interactive flow.
func dryRunCook(ctx context.Context, f cookFlags, rt maaext.Runtime, interactive bool) error {
	if f.dir != "" {
		if _, err := harness.CheckRecipeDir(f.dir, false); err != nil {
			return err
		}
	}
	o, done, err := maabackend.DryRun(rt, f.dir, "", f.caps)
	if err != nil {
		return err
	}
	defer done()
	banner := func(w io.Writer, o harness.Options) {
		fmt.Fprintf(w, "aliceloop cook --dry-run: a scripted model on %s cooks the simulator's menu chain in %s.\nSpend below is simulated: the fixture reports token counts from the request size, priced as gpt-6-astra on a temporary ledger with a $%.0f cap; nothing is billed.\n",
			o.Model.(harness.Endpoint).BaseURL, o.RecipeDir, o.Caps.BudgetUSD)
	}
	if !interactive {
		o.Out = os.Stdout
		banner(os.Stdout, o)
		return cookOutcome(cook(ctx, o))
	}
	name, _ := harness.RecipeName(o.RecipeDir)
	cfg := cooktui.Config{Dir: o.RecipeDir, Name: name, State: harness.DirNew, BudgetUSD: o.Caps.BudgetUSD, DryRun: true, Task: o.TaskBook,
		CapsLine: fmt.Sprintf("%d tool calls, %d inputs, %s", o.Caps.MaxToolCalls, o.Caps.MaxInputs, o.Caps.Timeout), Caps: o.Caps.View()}
	cfg.Run = dryRunFunc(o, banner)
	return runFlow(ctx, cfg)
}

// dryRunFunc runs the dry run's options from the interactive flow with the
// budget picked there; the scripted model ignores the typed task.
func dryRunFunc(o harness.Options, banner func(io.Writer, harness.Options)) cooktui.RunFunc {
	return func(ctx context.Context, p cooktui.Plan, h cooktui.Hooks) (cooktui.Result, error) {
		o.Caps.BudgetUSD = p.BudgetUSD
		o.OpenGuard = harness.SessionLedger(p.BudgetUSD)
		o.Out, o.Observe = h.Out, h.Observe
		banner(h.Out, o)
		return cook(ctx, o)
	}
}
