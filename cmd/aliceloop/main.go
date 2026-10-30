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
  run GAME RECIPE [--provider NAME] [--entry NODE[:TIMEOUT]]... [--controller native|maa] [--adb SERIAL] [--stop-on-blocker=false] [--launch-timeout 3m] [--timeout 10m] [--evidence-root PATH] [--queue DIR]
  cook [RECIPE_DIR] [--provider NAME] [--task FILE | --prompt TEXT] [--attach PATH]... [--game PATH] [--resume] [--budget-usd 5] [--max-tool-calls 200] [--max-inputs 60] [--timeout 2h]
  cook --dry-run [RECIPE_DIR]   (no task on a terminal: the interactive flow)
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
	c, src, e := loadConfig(args)
	if e != nil {
		return e
	}
	switch args[0] {
	case "doctor":
		return doctor(ctx, c, src)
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
	case "cook":
		return cookRecipe(ctx, args[1:], c)
	case "build":
		return errors.New("aliceloop build is now aliceloop cook (same flags; RECIPE_DIR defaults to the current directory)")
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

// loadConfig reads the configuration; cook and run take --provider NAME,
// which picks a profile for this invocation above ALICELOOP_PROVIDER and
// active, so it is read before the configuration is.
func loadConfig(args []string) (config.Config, config.Sources, error) {
	var o config.Options
	if args[0] == "cook" || args[0] == "run" {
		o.Provider = providerFlag(args[1:])
	}
	return config.LoadPathWith(config.Path(), o)
}

// providerFlag is --provider's value among args ("" when absent); the
// command's own flag set parses it again and ignores it.
func providerFlag(args []string) string {
	name := ""
	for i, a := range args {
		if a == "--" {
			break
		}
		switch {
		case (a == "--provider" || a == "-provider") && i+1 < len(args):
			name = args[i+1]
		case strings.HasPrefix(a, "--provider="):
			name = strings.TrimPrefix(a, "--provider=")
		case strings.HasPrefix(a, "-provider="):
			name = strings.TrimPrefix(a, "-provider=")
		}
	}
	return name
}

func doctor(ctx context.Context, c config.Config, src config.Sources) error {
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
	doctorLLM(w, c, src)
	jev := "Not configured"
	if c.JevEndpoint != "" {
		jev = "Endpoint configured"
	}
	if c.JevAPIKey != "" {
		jev += "; API key configured"
	}
	fmt.Fprintln(w, "Jev\tINFO\t", jev)
	if c.Provider() != config.ProviderLLM {
		fmt.Fprintf(w, "Decisions\tINFO\t%s %s; timeout=%s; images=%t (configuration only, not a connectivity test)\n", c.Provider(), c.DecisionModelName(), c.DecisionTimeout(), c.DecisionImages)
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
