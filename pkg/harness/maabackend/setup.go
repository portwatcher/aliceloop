package maabackend

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
	maaadb "github.com/MaaXYZ/maa-framework-go/v4/controller/adb"

	"github.com/portwatcher/aliceloop/pkg/agentcli"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

// The wiring `aliceloop cook` and the console's Cook page share.

// Model is the configured model: the OpenAI-compatible endpoint with its
// API key, or a coding agent's CLI (llm_provider claude_code or codex),
// which needs no key and whose use the ledger does not price.
func Model(c config.Config) (harness.Model, error) {
	if c.AgentProvider() {
		return Agent(c)
	}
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

// Agent is the configured coding agent, located now so a missing CLI
// fails before anything starts. A turn gets the request timeout, but
// never under agentcli.DefaultTimeout: the CLI's start is part of it.
func Agent(c config.Config) (agentcli.Agent, error) {
	a := agentcli.Agent{Kind: agentcli.Kind(c.LLMProviderName()), Path: c.AgentPath, Model: c.AgentModel, Effort: c.ReasoningEffort,
		Dir: filepath.Join(c.RuntimeDir, "agent"), Timeout: max(c.Timeout(), agentcli.DefaultTimeout)}
	if _, err := agentcli.Locate(a.Kind, a.Path); err != nil {
		return a, err
	}
	return a, nil
}

// Rates is the configured price of the configured model at base_url's
// origin, for the spend guard; none when pricing is unset, so the guard
// then knows only its built-in table.
func Rates(c config.Config) []spend.Rate {
	u, err := url.Parse(c.BaseURL)
	if c.AgentProvider() || !c.Pricing.Set() || err != nil || u.Host == "" {
		return nil
	}
	return []spend.Rate{{Model: c.Model, Origin: spend.Origin(u), InputUSDPerM: c.Pricing.InputUSDPerM, OutputUSDPerM: c.Pricing.OutputUSDPerM}}
}

// Quote is the guard's price for the configured model, margin included,
// or why the guard would refuse every request to it. A coding agent is
// unmetered: zero, with no error, since the ledger sees no request.
func Quote(c config.Config) (inputUSDPerM, outputUSDPerM float64, err error) {
	if c.AgentProvider() {
		return 0, 0, nil
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Host == "" {
		return 0, 0, errors.New("invalid base_url")
	}
	return spend.Quote(c.Model, spend.Origin(u), Rates(c))
}

// LiveController connects to a Windows window through AliceLoop's own
// driver (foreground input, the elevated helper for an elevated game) or to
// an Android device through Maa's ADB controller.
func LiveController(c config.Config, rt maaext.Runtime, serial string) func(context.Context, string) (maa.CustomController, *maa.Controller, error) {
	return func(ctx context.Context, title string) (maa.CustomController, *maa.Controller, error) {
		if serial == "" {
			if runtime.GOOS != "windows" {
				return nil, nil, errors.New("cooking for a window needs Windows; pass --adb SERIAL for Android")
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

// DryRunTask is the dry run's task book.
const DryRunTask = "Open the domain's source page from the simulator's main menu and teleport there."

// DryRun is a cook of the simulator's menu chain with the scripted model
// on a loopback server, a temporary ledger and Maa's OCR: the whole loop at
// $0. The sessions and games.json go under root; "" makes a new temporary
// directory, kept for inspection, which also holds the recipe when dir is
// "". The options lack Out, Clarifier answers only the executable
// question, and close releases the server and the backend.
func DryRun(rt maaext.Runtime, dir, root string, caps harness.Caps) (o harness.Options, close func(), err error) {
	if err := rt.Load(); err != nil {
		return o, nil, fmt.Errorf("the dry run reads the simulator with Maa's OCR: %w (aliceloop runtime install)", err)
	}
	face, err := sim.SystemCJKFace(sim.MenuFontSize, os.Getenv("ALICELOOP_TEST_CJK_FONT"))
	if err != nil {
		return o, nil, err
	}
	menu := sim.GenshinMenu()
	menu.Face = face
	return DryRunOn(rt, dir, root, caps, menu)
}

// DryRunOn is DryRun against another simulated menu, such as one under the
// benchmark's perturbations: the same script, which clicks fixed points.
func DryRunOn(rt maaext.Runtime, dir, root string, caps harness.Caps, world bridge.TargetDriver) (o harness.Options, close func(), err error) {
	server, err := harness.StartScript(harness.MenuChainScript())
	if err != nil {
		return o, nil, err
	}
	if o, close, err = Simulator(rt, dir, root, world); err != nil {
		server.Close()
		return o, nil, err
	}
	release := close
	close = func() { release(); server.Close() }
	if caps.BudgetUSD < 20 {
		caps.BudgetUSD = 20
	}
	o.Model, o.Caps = harness.Endpoint{BaseURL: server.URL, Model: "gpt-6-astra", API: "responses"}, caps
	o.OpenGuard = harness.SessionLedger(caps.BudgetUSD)
	return o, close, nil
}

// Simulator is a cook of the simulator's task against world without its
// model, guard and caps: Maa's OCR, a backend whose only window is the
// simulator ("sim"), no launcher, and the executable question answered.
// The sessions and games.json go under root; "" makes a new temporary
// directory, kept for inspection, which also holds the recipe when dir is
// "". close releases the backend.
func Simulator(rt maaext.Runtime, dir, root string, world bridge.TargetDriver) (o harness.Options, close func(), err error) {
	if err := rt.Load(); err != nil {
		return o, nil, fmt.Errorf("the dry run reads the simulator with Maa's OCR: %w (aliceloop runtime install)", err)
	}
	if root == "" {
		if root, err = os.MkdirTemp("", "aliceloop-dry-run-"); err != nil {
			return o, nil, err
		}
	}
	if dir == "" {
		dir = filepath.Join(root, "menu_chain")
	}
	exe, err := os.Executable()
	if err != nil {
		return o, nil, err
	}
	backend := &Backend{Runtime: rt, NewController: func(ctx context.Context, title string) (maa.CustomController, *maa.Controller, error) {
		if !strings.Contains("sim", title) {
			return nil, nil, fmt.Errorf("no simulator window titled %q", title)
		}
		return &maaext.DriverController{Driver: world, Ctx: ctx}, nil, nil
	}}
	return harness.Options{Root: filepath.Join(root, "cooks"), RecipeDir: dir, TaskBook: DryRunTask, Backend: backend,
		Clarifier: clarify.Scripted{Answers: map[string]clarify.Answer{"exe": {Text: exe}}},
		Games:     &harness.GameStore{Path: filepath.Join(root, "games.json")}, Launcher: harness.NoLauncher{}}, func() { backend.Close() }, nil
}
