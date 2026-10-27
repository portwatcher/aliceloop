package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/portwatcher/aliceloop/internal/webui"
	"github.com/portwatcher/aliceloop/pkg/actor"
	"github.com/portwatcher/aliceloop/pkg/bridge/maa"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/loop"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/planner"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/sandbox"
)

var version = "0.1.0"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if e := execute(ctx, os.Args[1:]); e != nil && !errors.Is(e, context.Canceled) {
		fmt.Fprintln(os.Stderr, "aliceloop:", e)
		os.Exit(1)
	}
}
func usage() {
	fmt.Println("AliceLoop — embodied task actors\n\nCommands:\n  version\n  doctor\n  runtime install [--dir PATH] [--no-ocr]\n  sandbox [status|up|down] [--name NAME] [--port 5555]\n  compile -i PROMPT_FILE -o RECIPE_YAML [--image SCREENSHOT_PNG] [--base RECIPE_YAML] [--attach DIR] [--answers ANSWERS_JSON] [--no-interactive] [--max-output-tokens N] [--validation-repair-rounds N]\n  run RECIPE_YAML [--ui] [--max-ticks N] [--driver DRIVER] [--resume]\n  bundle check DIR | bundle generate DIR | bundle run DIR (--window TITLE [--native] | --adb SERIAL) [--entry NODE[:TIMEOUT]]... [--stop-on-blocker] [--timeout 10m] [--queue DIR]\n  import bettergi --scripts DIR --out DIR [--map DIR] [--combat DIR]\n  serve [--port 7788] [--no-browser] [--keep-connected]\n  selftest")
	fmt.Println("\ncompile, run, serve: --budget-usd USD [--spend-ledger PATH] (persistent cumulative API cap)")
}
func execute(ctx context.Context, args []string) error {
	if len(args) == 0 {
		usage()
		return nil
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
		return loop.SelfTest(ctx, os.Stdout)
	case "import":
		return importCommand(args[1:])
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
		path, e := (maa.Installer{IncludeOCR: !*noOCR}).Install(ctx, *dir)
		if e == nil {
			fmt.Println("MaaFramework installed:", path)
		}
		return e
	case "sandbox":
		return runSandbox(ctx, args[1:], c)
	case "compile":
		return compile(ctx, args[1:], c)
	case "run":
		return run(ctx, args[1:], c)
	case "bundle":
		return bundleCommand(ctx, args[1:], c)
	case "serve":
		fs := flag.NewFlagSet("serve", flag.ContinueOnError)
		port := fs.Int("port", 7788, "local port")
		noBrowser := fs.Bool("no-browser", false, "do not open a browser")
		keepConnected := fs.Bool("keep-connected", false, "retain one Windows target connection between runs until the console exits")
		spendFlags(fs, &c)
		if e = fs.Parse(args[1:]); e != nil {
			return e
		}
		ctx, reportSpend, e := spendingContext(ctx, fs, c)
		if e != nil {
			return e
		}
		defer reportSpend()
		s := webui.New(ctx, c)
		s.KeepConnected = *keepConnected
		defer s.Close()
		stop, errs, e := serve(s, *port, !*noBrowser)
		if e != nil {
			return e
		}
		defer stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case e := <-errs:
			return e
		}
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}
func run(ctx context.Context, args []string, c config.Config) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	ui := fs.Bool("ui", false, "show dashboard")
	maxTicks := fs.Int("max-ticks", 0, "maximum ticks (0 means until complete)")
	driver := fs.String("driver", "", "override recipe driver")
	resume := fs.Bool("resume", false, "resume adjacent checkpoint")
	noRecovery := fs.Bool("no-recovery", false, "stop on every escalation trigger instead of asking the planner; tactical decisions stay enabled")
	state := fs.String("state", "", "checkpoint path (default: recipe.state.json)")
	noBrowser := fs.Bool("no-browser", false, "do not open a browser")
	evidenceDir := fs.String("evidence-dir", "", "new local directory for per-tick screenshots and observation events")
	spendFlags(fs, &c)
	path := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		path = args[0]
		args = args[1:]
	}
	if e := fs.Parse(args); e != nil {
		return e
	}
	if path == "" && fs.NArg() == 1 {
		path = fs.Arg(0)
	} else if fs.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments")
	}
	if path == "" {
		return fmt.Errorf("run requires a recipe file")
	}
	if *maxTicks < 0 {
		return fmt.Errorf("max-ticks cannot be negative")
	}
	ctx, reportSpend, e := spendingContext(ctx, fs, c)
	if e != nil {
		return e
	}
	defer reportSpend()
	r, e := recipe.Load(path)
	if e != nil {
		return e
	}
	if *driver != "" {
		r.Target.Driver = *driver
		if e = r.Validate(); e != nil {
			return e
		}
	}
	if *state == "" {
		*state = path + ".state.json"
	}
	bus := actor.NewBus[loop.Event]()
	defer bus.Close()
	var server *webui.Server
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if *ui {
		server = webui.New(ctx, c)
		server.ReadOnly = true
		defer server.Close()
		bus = server.Events
		stop, errs, e := serve(server, 7788, !*noBrowser)
		if e != nil {
			return e
		}
		defer stop()
		go func() {
			select {
			case e := <-errs:
				if e != nil {
					fmt.Fprintln(os.Stderr, e)
					cancel()
				}
			case <-ctx.Done():
			}
		}()
	}
	events, unsub := bus.Subscribe(128)
	defer unsub()
	evidence, err := openEvidence(*evidenceDir)
	if err != nil {
		return err
	}
	defer evidence.close()
	done := make(chan struct{})
	var evidenceError error
	go func() {
		defer close(done)
		for event := range events {
			if evidenceError == nil {
				if err := evidence.write(event); err != nil {
					evidenceError = err
					cancel()
				}
			}
			if event.Message != "" {
				fmt.Printf("%s %s\n", event.Time.Format("15:04:05"), event.Message)
			}
		}
	}()
	defer func() { unsub(); <-done }()
	warn := func(s string) { bus.Publish(loop.Event{Time: time.Now(), Kind: "log", Message: s}) }
	d, e := loop.NewDriver(r, c, warn)
	if e != nil {
		return e
	}
	engine := &loop.Engine{Recipe: r, Driver: d, Decider: loop.NewDecider(c, func(e error) { warn("fallback: " + e.Error()) }), Planner: loop.NewPlanner(c), NoRecovery: *noRecovery, Bus: bus, MaxTicks: *maxTicks, Realtime: true, StatePath: *state, Resume: *resume}
	var result loop.Result
	e = actor.Supervise(ctx, actor.Func(func(ctx context.Context) error { var err error; result, err = engine.Run(ctx); return err }))
	unsub()
	<-done
	if evidenceError != nil {
		return fmt.Errorf("save run evidence: %w", evidenceError)
	}
	fmt.Printf("Completed: %t; ticks: %d; visited: %d; tasks: %d\n", result.Completed, result.Ticks, len(result.Visited), result.TasksCompleted)
	printPlan(os.Stdout, result.Plan)
	return e
}
func serve(s *webui.Server, port int, launch bool) (func(), <-chan error, error) {
	if port < 1 || port > 65535 {
		return nil, nil, fmt.Errorf("port must be 1–65535")
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	listener, e := net.Listen("tcp", addr)
	if e != nil {
		return nil, nil, e
	}
	server := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	errs := make(chan error, 1)
	go func() {
		e := server.Serve(listener)
		if errors.Is(e, http.ErrServerClosed) {
			e = nil
		}
		errs <- e
	}()
	url := "http://" + addr
	fmt.Println("Dashboard:", url)
	if launch {
		openBrowser(url)
	}
	stop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if e := server.Shutdown(ctx); e != nil {
			server.Close()
		}
	}
	return stop, errs, nil
}
func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Dir = config.HomeDir()
	if h, e := os.UserHomeDir(); e == nil {
		cmd.Dir = h
	}
	if e := cmd.Start(); e == nil {
		go cmd.Wait()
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
	if path, e := maa.FindLibrary(c.RuntimeDir, c.MAALibPath); e != nil {
		fmt.Fprintln(w, "MaaFramework\tOPTIONAL\tNot installed; native drivers available")
	} else {
		v, e := maa.Version(path)
		if e != nil {
			fmt.Fprintln(w, "MaaFramework\tERROR\t", e)
		} else {
			ocrStatus := ""
			if res := maa.FindResource(c.RuntimeDir, c.MAAResourcePath); res != "" {
				ocrStatus = "; OCR bundle ready"
			}
			fmt.Fprintf(w, "MaaFramework\tOK\t%s (%s)%s\n", v, path, ocrStatus)
		}
		rt := maaext.Runtime{RuntimeDir: c.RuntimeDir, LibraryPath: c.MAALibPath, ResourcePath: c.MAAResourcePath}
		if e := rt.Load(); e != nil {
			fmt.Fprintln(w, "Maa binding\tERROR\t", e)
		} else {
			fmt.Fprintf(w, "Maa binding\tOK\tmaa-framework-go loaded %s; bundles can run through Maa's Tasker\n", maaext.Version())
		}
	}
	llm := "Not configured; heuristic decisions only"
	if loop.HasLLM(c) {
		llm = fmt.Sprintf("Configured: %s (%s; credentials hidden)", c.Model, c.LLMAPI)
		if c.PlannerWebSearch {
			llm += fmt.Sprintf("; compile web search on, at most %d searches per request", planner.MaxWebSearchCalls)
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
