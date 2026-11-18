package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/portwatcher/aliceloop/internal/desktop"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/calib"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/sandbox"
	"github.com/portwatcher/aliceloop/pkg/update"
)

// version is the release's, set by the release workflow (-X
// main.version=...); a build from source is a dev build, which never
// updates itself.
var version = "0.0.0-dev"

func main() {
	desktop.AttachConsole()
	if exe, err := update.Executable(); err == nil {
		update.Cleanup(exe)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if e := execute(ctx, os.Args[1:]); e != nil && !errors.Is(e, context.Canceled) {
		fmt.Fprintln(os.Stderr, "aliceloop:", e)
		var c exitCode
		if errors.As(e, &c) {
			os.Exit(c.code)
		}
		os.Exit(1)
	}
}
func usage() {
	fmt.Println(`AliceLoop — embodied task actors

Commands (aliceloop alone runs desktop):
  desktop
  version
  update [--check]
  doctor
  runtime install [--dir PATH] [--no-ocr] [--no-models]
  sandbox [status|up|down] [--name NAME] [--port 5555]
  recipe check DIR | generate DIR | pack DIR [-o FILE.zip] | install FILE.zip [--force] | list | remove NAME
  run GAME RECIPE [--provider NAME] [--entry NODE[:TIMEOUT]]... [--adb SERIAL] [--stop-on-blocker=false] [--launch-timeout 3m] [--timeout 10m] [--evidence-root PATH] [--queue DIR]
  cook [RECIPE_DIR] [--provider NAME] [--task FILE | --prompt TEXT] [--attach PATH]... [--game PATH] [--resume] [--budget-usd 5] [--max-tool-calls 200] [--max-inputs 60] [--timeout 2h]
  cook --dry-run [RECIPE_DIR]   (no task on a terminal: the interactive flow)
  import bettergi --scripts DIR --out DIR [--map DIR] [--combat DIR]
  serve [--port 7788] [--no-browser]
  locate MAP (--window TITLE | --frames DIR) [--hud FILE] [--hfov DEG] [--seconds N] [--server URL]   (3D route map; captures only)
  sight MODEL (--window TITLE | --frames DIR) [--conf C] [--provider NAME] [--seconds N] [--save DIR]   (a detector on the window's frames: what it finds, how fast; captures only)
  calibrate MAP --window TITLE --plan FILE [--hud FILE] [--hfov DEG]   (measures what each control input does, in the 3D map)
  follow MAP (--window TITLE | --frames DIR) --from S [--to S] [--swim FROM:TO]... --yaw-px N --pitch-px N [--hold]   (repeats the walkthrough's views; F8 stops)
  combat --window TITLE --spec FILE [--fight --yaw-px N]   (reads a fight's signs live, without input; --fight fights one; F8 stops)
  record --window TITLE [--fps 20] [--seconds N]           (records your own play: the window as a video, every key and mouse input with its time; Pause stops)
  rehearse RECIPE_DIR (--video FILE | --frames DIR) [--judge] [--baseline RUN]   (the recipe on a video's frames, no game: the state it takes on each, scored by the model)
  shadow RECIPE_DIR --window TITLE [--seconds N]   (the recipe beside the player, no input: its state and the state it would take on each frame of the game)
  regress RECIPE_DIR --set FILE --frames DIR [--min 0.97] [--baseline RUN]   (the regression gate: the recipe on a labelled set, each miss traced to its layer)
  selftest [DIR...]
  bench [--suite run|cook-dry|cook] [--scenario NAME]... [--seeds N] [--out bench/results] [--baseline FILE] [--tolerance 0.1] [--provider NAME --budget-usd X]`)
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
		fmt.Printf("AliceLoop %s %s/%s\ndrivers: sim, adb, maa (runtime), win32 (Interception; Windows only)\n", version, runtime.GOOS, runtime.GOARCH)
		return nil
	case "selftest":
		return selftest(ctx, os.Stdout, args[1:])
	case "import":
		return importCommand(args[1:])
	case "recipe":
		return recipeCommand(args[1:])
	case "update":
		exe, err := update.Executable()
		if err != nil {
			return err
		}
		return updateCommand(ctx, os.Stdout, args[1:], exe)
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
			return fmt.Errorf("usage: aliceloop runtime install [--dir PATH] [--no-ocr] [--no-models]")
		}
		fs := flag.NewFlagSet("runtime install", flag.ContinueOnError)
		dir := fs.String("dir", c.RuntimeDir, "runtime installation directory")
		noOCR := fs.Bool("no-ocr", false, "skip MaaCommonAssets OCR model installation")
		noModels := fs.Bool("no-models", false, "skip classifier model installation (recipes with classify nodes then cannot run)")
		if e = fs.Parse(args[2:]); e != nil {
			return e
		}
		return installRuntime(ctx, os.Stdout, *dir, !*noOCR, !*noModels, nil)
	case "sandbox":
		return runSandbox(ctx, args[1:], c)
	case "run":
		return runRecipe(ctx, args[1:], c)
	case "locate":
		return locate(ctx, args[1:], c, os.Stdout)
	case "sight":
		return sightCommand(ctx, args[1:], c, os.Stdout)
	case "calibrate":
		return calibrate(ctx, args[1:], c, os.Stdout)
	case "follow":
		return followCommand(ctx, args[1:], c, os.Stdout)
	case "combat":
		return combatCommand(ctx, args[1:], c, os.Stdout)
	case "record":
		return recordCommand(ctx, args[1:], c, os.Stdout)
	case "rehearse":
		return rehearseCommand(ctx, args[1:], c, os.Stdout)
	case "shadow":
		return shadowCommand(ctx, args[1:], c, os.Stdout)
	case "regress":
		return regressCommand(ctx, args[1:], c, os.Stdout)
	case "bench":
		return benchCommand(ctx, args[1:], c, os.Stdout)
	case "cook":
		return cookRecipe(ctx, args[1:], c)
	case "build":
		return errors.New("aliceloop build is now aliceloop cook (same flags; RECIPE_DIR defaults to the current directory)")
	case "desktop", "serve":
		return runConsole(ctx, args, c)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

// loadConfig reads the configuration; cook, run and bench take --provider NAME,
// which picks a profile for this invocation above ALICELOOP_PROVIDER and
// active, so it is read before the configuration is.
func loadConfig(args []string) (config.Config, config.Sources, error) {
	var o config.Options
	if args[0] == "cook" || args[0] == "run" || args[0] == "bench" {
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
	doctorDeps(ctx, w, consoleDeps(c))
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
	doctorCalibration(w, calib.Dir())
	fmt.Fprintln(w, "Simulator\tOK\taliceloop selftest")
	return nil
}

// doctorCalibration lists the games this machine has a calibration
// profile for (pkg/calib): a run of their recipes uses its values.
func doctorCalibration(w io.Writer, dir string) {
	names, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(names) == 0 {
		fmt.Fprintf(w, "Calibration\tINFO\tno profile in %s (aliceloop calibrate MAP ... --save GAME)\n", dir)
		return
	}
	for _, n := range names {
		game := strings.TrimSuffix(filepath.Base(n), ".json")
		p, _, err := calib.Load(dir, game)
		if err != nil {
			fmt.Fprintf(w, "Calibration\tFAIL\t%v\n", err)
			continue
		}
		fmt.Fprintf(w, "Calibration\tOK\t%s: yaw %g px/°, pitch %g px/°, hfov %g°, camera arm in %d maps (%s)\n",
			game, p.YawPxPerDegree, p.PitchPxPerDegree, p.HFOVDeg, len(p.CameraArm), p.Updated.Format("2006-01-02"))
	}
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
