package runrecipe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/deps"
	"github.com/portwatcher/aliceloop/pkg/launch"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// recordingLauncher records every window search and start; a run whose
// preflight fails must leave it empty.
type recordingLauncher struct {
	mu    sync.Mutex
	calls []string
}

func (l *recordingLauncher) record(call string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, call)
}

func (l *recordingLauncher) Windows(title string) ([]launch.Window, error) {
	l.record("windows " + title)
	return nil, nil
}

func (l *recordingLauncher) Start(exe string, elevate bool) (uint32, error) {
	l.record("start " + exe)
	return 0, errors.New("the test launcher starts nothing")
}

func (l *recordingLauncher) Elevated() bool {
	l.record("elevated")
	return false
}

// present is a required dependency whose check passes.
var present = deps.Func{CheckFunc: func(context.Context) deps.Status {
	return deps.Status{Name: "maa", Title: "MaaFramework runtime", Required: true, OK: true}
}}

func quiet(string, ...any) {}

// A run on a home without the runtime fails before the game is searched
// for or started (no permission prompt), remembers no path, opens no
// evidence, and says how to install what is missing.
func TestRunOnAnEmptyHomeTouchesNothing(t *testing.T) {
	home := isolatedHome(t)
	c := config.Config{RuntimeDir: filepath.Join(home, "runtime"), ADBPath: "adb"}
	exe := filepath.Join(t.TempDir(), "ZenlessZoneZero.exe")
	if err := os.WriteFile(exe, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := &recordingLauncher{}
	_, err := Prepare(context.Background(), Options{Game: exe, Recipe: filepath.Join("..", "..", "examples", "zzz_daily"), Launcher: fake, Log: quiet}, c)
	var missing *deps.MissingError
	if !errors.As(err, &missing) || len(missing.Deps) != 3 {
		t.Fatalf("want the runtime, the OCR models and the flash classifier missing: %v", err)
	}
	for _, want := range []string{"MaaFramework runtime (not installed)", "OCR models", "Classifier models (zzz_flash not installed)", "aliceloop runtime install", "安装依赖"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("%q lacks %q", err, want)
		}
	}
	if len(fake.calls) > 0 {
		t.Fatalf("the launcher was used: %v", fake.calls)
	}
	if got, _ := Games().Remembered("zenless_zone_zero"); got != "" {
		t.Fatalf("a failed preflight remembered %q", got)
	}
	if _, err := os.Stat(filepath.Join(home, "runs")); !os.IsNotExist(err) {
		t.Fatalf("evidence opened: %v", err)
	}
}

// An android recipe needs adb: an empty or wrong adb_path fails the
// preflight, before the device is connected.
func TestAndroidRunNeedsADB(t *testing.T) {
	home := isolatedHome(t)
	dir := filepath.Join(t.TempDir(), "menu_chain")
	r := recipe.MenuChain()
	r.Game.Platform = recipe.PlatformAndroid
	r.Entries = []recipe.Entry{{Name: "Start", Timeout: "2m"}}
	if err := r.Write(dir); err != nil {
		t.Fatal(err)
	}
	for _, adb := range []string{"", filepath.Join(home, "no-adb", "adb.exe")} {
		fake := &recordingLauncher{}
		c := config.Config{RuntimeDir: filepath.Join(home, "runtime"), ADBPath: adb}
		_, err := Prepare(context.Background(), Options{Game: "-", Recipe: dir, Serial: "emulator-5554", Launcher: fake, Log: quiet,
			Deps: []deps.Dependency{present}}, c)
		if err == nil || !strings.Contains(err.Error(), "adb_path") {
			t.Fatalf("adb_path %q: %v", adb, err)
		}
		if len(fake.calls) > 0 {
			t.Fatalf("the launcher was used: %v", fake.calls)
		}
	}
	// Without --adb the controller is refused the same way.
	_, err := Prepare(context.Background(), Options{Game: "-", Recipe: dir, Log: quiet, Deps: []deps.Dependency{present}},
		config.Config{ADBPath: "adb"})
	if err == nil || !strings.Contains(err.Error(), "--adb") {
		t.Fatalf("android without --adb: %v", err)
	}
}

// With its dependencies present a Windows recipe passes on Windows with
// the default controller.
func TestPreflightPassesWithItsPrerequisites(t *testing.T) {
	isolatedHome(t)
	l, err := recipe.Load(filepath.Join("..", "..", "examples", "zzz_daily"))
	if err != nil {
		t.Fatal(err)
	}
	err = Preflight(context.Background(), Options{Game: "-", Deps: []deps.Dependency{present}}, l, config.Config{})
	if runtime.GOOS == "windows" {
		inputErr := win32.CheckInput()
		if inputErr == nil && err != nil {
			t.Fatal(err)
		}
		if inputErr != nil && (err == nil || !strings.Contains(err.Error(), "Windows input driver")) {
			t.Fatalf("missing driver: %v", err)
		}
	}
	if runtime.GOOS != "windows" && (err == nil || !strings.Contains(err.Error(), "targets windows")) {
		t.Fatalf("windows recipe elsewhere: %v", err)
	}
}

// A recipe whose classify nodes name a model requires it: a home without
// it says which model is missing and how to install it.
func TestPreflightRequiresTheRecipesClassifierModels(t *testing.T) {
	home := isolatedHome(t)
	dir := filepath.Join(t.TempDir(), "menu_chain")
	r := recipe.MenuChain()
	r.Nodes = append(r.Nodes, recipe.Node{Name: "Flash", Action: recipe.Action{Type: recipe.DoNothing},
		Recognition: recipe.Recognition{Type: recipe.NeuralNetworkClassify, Classify: &recipe.ClassifyParams{Model: "zzz_flash", Expected: []string{"red"}}}})
	if err := r.Write(dir); err != nil {
		t.Fatal(err)
	}
	l, err := recipe.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	err = Preflight(context.Background(), Options{Game: "-"}, l, config.Config{RuntimeDir: filepath.Join(home, "runtime")})
	var missing *deps.MissingError
	if !errors.As(err, &missing) || len(missing.Deps) != 3 || !strings.Contains(err.Error(), "Classifier models (zzz_flash not installed)") {
		t.Fatalf("want the runtime, OCR and the classifier model missing: %v", err)
	}
}
