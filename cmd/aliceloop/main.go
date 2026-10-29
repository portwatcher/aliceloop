package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/portwatcher/aliceloop/internal/desktop"
	"github.com/portwatcher/aliceloop/internal/webui"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/planner"
	"github.com/portwatcher/aliceloop/pkg/sandbox"
)

var version = "0.1.0"

func main() {
	desktop.AttachConsole()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if e := execute(ctx, os.Args[1:]); e != nil && !errors.Is(e, context.Canceled) {
		fmt.Fprintln(os.Stderr, "aliceloop:", e)
		os.Exit(1)
	}
}
func usage() {
	fmt.Println(`AliceLoop — embodied task actors

Commands (aliceloop alone runs desktop):
  desktop
  version
  doctor
  runtime install [--dir PATH] [--no-ocr]
  sandbox [status|up|down] [--name NAME] [--port 5555]
  recipe check DIR | generate DIR | pack DIR [-o FILE.zip] | install FILE.zip [--force] | list | remove NAME
  run GAME RECIPE [--entry NODE[:TIMEOUT]]... [--controller native|maa] [--adb SERIAL] [--stop-on-blocker=false] [--launch-timeout 3m] [--timeout 10m] [--evidence-root PATH] [--queue DIR]
  build RECIPE_DIR [--task FILE] [--game PATH] [--resume] [--budget-usd 5] [--max-tool-calls 200] [--max-inputs 60] [--timeout 2h]
  build --dry-run [RECIPE_DIR]
  import bettergi --scripts DIR --out DIR [--map DIR] [--combat DIR]
  serve [--port 7788] [--no-browser]
  selftest [DIR...]`)
}
func execute(ctx context.Context, args []string) error {
	if len(args) == 0 {
		args = []string{"desktop"}
	}
	switch args[0] {
	case "--internal-win32-helper":
		return win32.RunElevatedHelper(ctx, args[1:])
	case "help", "--help", "-h":
		usage()
		return nil
	case "version":
		fmt.Printf("AliceLoop %s %s/%s\ndrivers: sim, adb, maa (runtime), win32 (Windows only)\n", version, runtime.GOOS, runtime.GOARCH)
		return nil
	case "selftest":
		return selftest(ctx, os.Stdout, args[1:])
	case "import":
		return importCommand(args[1:])
	case "recipe":
		return recipeCommand(args[1:])
	}
	c, e := config.Load()
	if e != nil {
		return e
	}
	switch args[0] {
	case "doctor":
		return doctor(ctx, c)
	case "runtime":
		if len(args) < 2 || args[1] != "install" {
			return fmt.Errorf("usage: aliceloop runtime install [--dir PATH] [--no-ocr]")
		}
		fs := flag.NewFlagSet("runtime install", flag.ContinueOnError)
		dir := fs.String("dir", c.RuntimeDir, "runtime installation directory")
		noOCR := fs.Bool("no-ocr", false, "skip MaaCommonAssets OCR model installation")
		if e = fs.Parse(args[2:]); e != nil {
			return e
		}
		path, e := (maaext.Installer{IncludeOCR: !*noOCR}).Install(ctx, *dir)
		if e == nil {
			fmt.Println("MaaFramework installed:", path)
		}
		return e
	case "sandbox":
		return runSandbox(ctx, args[1:], c)
	case "run":
		return runRecipe(ctx, args[1:], c)
	case "build":
		return buildRecipe(ctx, args[1:], c)
	case "desktop":
		return desktop.Run(ctx, webui.New(ctx, c), desktop.MyGo{}, os.Stdout)
	case "serve":
		fs := flag.NewFlagSet("serve", flag.ContinueOnError)
		port := fs.Int("port", desktop.DefaultPort, "local port")
		noBrowser := fs.Bool("no-browser", false, "do not open a browser")
		if e = fs.Parse(args[1:]); e != nil {
			return e
		}
		return desktop.Serve(ctx, webui.New(ctx, c), *port, !*noBrowser, os.Stdout)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}
func doctor(ctx context.Context, c config.Config) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	defer w.Flush()
	fmt.Fprintln(w, "CHECK\tSTATUS\tDETAIL")
	fmt.Fprintf(w, "Platform\tOK\t%s/%s; CGO not required\n", runtime.GOOS, runtime.GOARCH)
	if path, e := exec.LookPath(c.ADBPath); e != nil {
		fmt.Fprintln(w, "ADB\tMISSING\tInstall Android platform-tools for Android targets")
	} else {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		b, e := exec.CommandContext(ctx, path, "devices", "-l").CombinedOutput()
		if e != nil {
			fmt.Fprintln(w, "ADB\tERROR\t", e)
		} else {
			fmt.Fprintln(w, "ADB\tOK\t", strings.ReplaceAll(strings.TrimSpace(string(b)), "\n", "; "))
		}
	}
	if path, e := maaext.FindLibrary(c.RuntimeDir, c.MAALibPath); e != nil {
		fmt.Fprintln(w, "MaaFramework\tOPTIONAL\tNot installed; run aliceloop runtime install")
	} else {
		rt := maaext.Runtime{RuntimeDir: c.RuntimeDir, LibraryPath: c.MAALibPath, ResourcePath: c.MAAResourcePath}
		if e := rt.Load(); e != nil {
			fmt.Fprintln(w, "MaaFramework\tERROR\t", e)
		} else {
			ocrStatus := ""
			if rt.Resource() != "" {
				ocrStatus = "; OCR models ready"
			}
			fmt.Fprintf(w, "MaaFramework\tOK\t%s (%s), loaded through maa-framework-go%s\n", maaext.Version(), path, ocrStatus)
		}
	}
	llm := "Not configured; runs make no model calls"
	if c.APIKey != "" || os.Getenv("ALICELOOP_BASE_URL") != "" || (c.BaseURL != "" && c.BaseURL != "https://api.openai.com/v1") {
		llm = fmt.Sprintf("Configured: %s (%s; credentials hidden)", c.Model, c.LLMAPI)
		if c.PlannerWebSearch {
			llm += fmt.Sprintf("; web search on, at most %d searches per request", planner.MaxWebSearchCalls)
		}
	}
	fmt.Fprintln(w, "LLM\tINFO\t", llm)
	if c.BudgetUSD > 0 {
		fmt.Fprintf(w, "API budget\tINFO\tUSD %.6f cumulative cap; ledger %s (configuration only)\n", c.BudgetUSD, c.SpendLedger)
	}
	jev := "Not configured"
	if c.JevEndpoint != "" {
		jev = "Endpoint configured"
	}
	if c.JevAPIKey != "" {
		jev += "; API key configured"
	}
	fmt.Fprintln(w, "Jev\tINFO\t", jev)
	if c.DecisionProvider == "openai_decisions" {
		fmt.Fprintf(w, "Decisions\tINFO\tOpenAI %s; timeout=%s; images=%t (configuration only, not a connectivity test)\n", c.DecisionModel, c.DecisionTimeout(), c.DecisionImages)
	}
	sb := sandbox.Spec{ADBPath: c.ADBPath}
	sb.Defaults(c.RuntimeDir)
	if st, e := sb.Inspect(ctx); e == nil {
		state := "OPTIONAL"
		if st.Running {
			state = "OK"
		}
		fmt.Fprintf(w, "Sandbox\t%s\t%s (%s)\n", state, st.Name, st.Detail)
	}
	fmt.Fprintln(w, "Simulator\tOK\taliceloop selftest")
	return nil
}
func runSandbox(ctx context.Context, args []string, c config.Config) error {
	action := "status"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action = args[0]
		args = args[1:]
	}
	var s sandbox.Spec
	s.ADBPath = c.ADBPath
	s.Defaults(c.RuntimeDir)
	fs := flag.NewFlagSet("sandbox", flag.ContinueOnError)
	fs.StringVar(&s.Name, "name", s.Name, "container name")
	fs.StringVar(&s.Image, "image", s.Image, "Redroid container image")
	fs.IntVar(&s.Port, "port", s.Port, "local ADB port")
	fs.IntVar(&s.Width, "width", s.Width, "screen width")
	fs.IntVar(&s.Height, "height", s.Height, "screen height")
	fs.IntVar(&s.DPI, "dpi", s.DPI, "screen DPI")
	fs.StringVar(&s.DataDir, "data-dir", s.DataDir, "persistent /data host directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	switch action {
	case "status":
		st, err := s.Inspect(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("%s: %s (image=%s)\n", st.Name, st.Detail, st.Image)
		return nil
	case "up":
		st, err := s.Up(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("%s: %s\n", st.Name, st.Detail)
		return nil
	case "down":
		if err := s.Down(ctx); err != nil {
			return err
		}
		fmt.Printf("%s: stopped\n", s.Name)
		return nil
	default:
		return fmt.Errorf("usage: aliceloop sandbox [status|up|down] [--name NAME] [--port 5555]")
	}
}
