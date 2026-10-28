package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
	maaadb "github.com/MaaXYZ/maa-framework-go/v4/controller/adb"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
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
	budget := fs.Float64("budget-usd", defaults.BudgetUSD, "dollars this session may spend on model requests, across resumes")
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
	model, err := buildModel(c)
	if err != nil {
		return err
	}
	o.Model = model
	if o.Clarifier, err = buildClarifier(*answers, *game); err != nil {
		return err
	}
	if *ledger != "" {
		if o.Guard, err = spend.Open(*ledger, *budget); err != nil {
			return err
		}
	} else {
		o.OpenGuard = harness.SessionLedger(*budget)
	}
	backend := &maabackend.Backend{Runtime: rt, NewController: liveController(c, rt, *serial)}
	defer backend.Close()
	o.Backend = backend
	fmt.Printf("aliceloop build: model %s over %s, caps $%.2f, %d tool calls, %d inputs, %s. It launches the game and sends it input; Ctrl-C stops and --resume continues.\n",
		model.Model, c.BaseURL, caps.BudgetUSD, caps.MaxToolCalls, caps.MaxInputs, caps.Timeout)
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

func buildModel(c config.Config) (harness.Endpoint, error) {
	key := c.APIKey
	if key == "" && c.APIKeyFile != "" {
		path := c.APIKeyFile
		if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
			home, err := os.UserHomeDir()
			if err != nil {
				return harness.Endpoint{}, err
			}
			path = filepath.Join(home, path[2:])
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return harness.Endpoint{}, fmt.Errorf("read api_key_file: %w", err)
		}
		key = strings.TrimSpace(string(b))
	}
	if key == "" {
		return harness.Endpoint{}, errors.New("no API key: set api_key_file in ~/.aliceloop/config.yaml or ALICELOOP_API_KEY (docs/openai.md)")
	}
	return harness.Endpoint{BaseURL: c.BaseURL, APIKey: key, Model: c.Model, API: c.LLMAPI, ReasoningEffort: c.ReasoningEffort}, nil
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

// liveController connects to a Windows window through AliceLoop's own
// driver (foreground input, the elevated helper for an elevated game) or to
// an Android device through Maa's ADB controller.
func liveController(c config.Config, rt maaext.Runtime, serial string) func(context.Context, string) (maa.CustomController, *maa.Controller, error) {
	return func(ctx context.Context, title string) (maa.CustomController, *maa.Controller, error) {
		if serial == "" {
			if runtime.GOOS != "windows" {
				return nil, nil, errors.New("window builds need Windows; pass --adb SERIAL for Android")
			}
			if _, err := win32.FindWindow(title); err != nil {
				return nil, nil, err
			}
			return &maaext.DriverController{Driver: &win32.Driver{Title: title, InputMethod: 1}, Ctx: ctx}, nil, nil
		}
		if err := rt.Load(); err != nil {
			return nil, nil, err
		}
		adbPath, err := exec.LookPath(c.ADBPath)
		if err != nil {
			return nil, nil, err
		}
		lib, err := maaext.FindLibrary(c.RuntimeDir, c.MAALibPath)
		if err != nil {
			return nil, nil, err
		}
		agentPath := filepath.Join(filepath.Dir(filepath.Dir(lib)), "share", "MaaAgentBinary")
		ctrl, err := maa.NewAdbController(adbPath, serial, maaadb.ScreencapDefault, maaadb.InputDefault, "{}", agentPath)
		return nil, ctrl, err
	}
}

// dryRunBuild builds the simulator's menu chain with the scripted model on
// a loopback server, a temporary ledger and Maa's OCR: the whole loop at $0.
func dryRunBuild(ctx context.Context, dir string, caps harness.Caps, rt maaext.Runtime) error {
	tmp, err := os.MkdirTemp("", "aliceloop-dry-run-")
	if err != nil {
		return err
	}
	if dir == "" {
		dir = filepath.Join(tmp, "menu_chain")
	}
	if err := rt.Load(); err != nil {
		return fmt.Errorf("the dry run reads the simulator with Maa's OCR: %w (aliceloop runtime install)", err)
	}
	face, err := sim.SystemCJKFace(20, os.Getenv("ALICELOOP_TEST_CJK_FONT"))
	if err != nil {
		return err
	}
	menu := sim.GenshinMenu()
	menu.Face = face
	server, err := harness.StartScript(harness.MenuChainScript())
	if err != nil {
		return err
	}
	defer server.Close()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	backend := &maabackend.Backend{Runtime: rt, NewController: func(ctx context.Context, title string) (maa.CustomController, *maa.Controller, error) {
		if !strings.Contains("sim", title) {
			return nil, nil, fmt.Errorf("no simulator window titled %q", title)
		}
		return &maaext.DriverController{Driver: menu, Ctx: ctx}, nil, nil
	}}
	defer backend.Close()
	if caps.BudgetUSD < 20 {
		caps.BudgetUSD = 20
	}
	fmt.Printf("aliceloop build --dry-run: a scripted model on %s builds the simulator's menu chain in %s.\nSpend below is simulated: the fixture reports token counts from the request size, priced as gpt-6-astra on a temporary ledger with a $%.0f cap; nothing is billed.\n", server.URL, dir, caps.BudgetUSD)
	return runBuild(ctx, harness.Options{Root: filepath.Join(tmp, "builds"), RecipeDir: dir, TaskBook: "Open the domain's source page from the simulator's main menu and teleport there.",
		Backend: backend, Model: harness.Endpoint{BaseURL: server.URL, Model: "gpt-6-astra", API: "responses"},
		OpenGuard: harness.SessionLedger(caps.BudgetUSD), Caps: caps, Out: os.Stdout,
		Clarifier: clarify.Scripted{Answers: map[string]clarify.Answer{"exe": {Text: exe}}},
		Games:     &harness.GameStore{Path: filepath.Join(tmp, "games.json")}, Launcher: harness.NoLauncher{}})
}
