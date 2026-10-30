package runrecipe

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
	"unsafe"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
	maaadb "github.com/MaaXYZ/maa-framework-go/v4/controller/adb"
	maawin32 "github.com/MaaXYZ/maa-framework-go/v4/controller/win32"

	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/launch"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// attachSettle is how long an attached game may take to reach a start
// screen on its own (a loading screen) before that is a blocker.
const attachSettle = 20 * time.Second

// DefaultController is native (AliceLoop's Win32 driver) on Windows and
// Maa's own controller elsewhere.
func DefaultController() string {
	if runtime.GOOS == "windows" {
		return "native"
	}
	return "maa"
}

// Library is the installed recipes, ~/.aliceloop/recipes.
func Library() recipe.Library {
	return recipe.Library{Root: filepath.Join(config.HomeDir(), "recipes")}
}

// Games is the remembered executables, ~/.aliceloop/games.json.
func Games() launch.Games { return launch.Games{Path: filepath.Join(config.HomeDir(), "games.json")} }

// ResolveRecipe finds RECIPE: a directory, a .zip (unpacked to a temporary
// directory for this run) or an installed recipe's name (recipe.Resolve).
func ResolveRecipe(arg string, lib recipe.Library) (string, func(), error) {
	return recipe.Resolve(arg, lib)
}

// GameRecord is the target part of run.json.
type GameRecord struct {
	ID         string `json:"id"`
	Executable string `json:"executable,omitempty"`
	Window     string `json:"window,omitempty"`
	Process    string `json:"process,omitempty"`
	Launched   bool   `json:"launched"`
	PID        uint32 `json:"pid,omitempty"`
	Device     string `json:"device,omitempty"`
}

// Factory makes a run's controller: a custom one wrapping an AliceLoop
// driver, or a Maa controller.
type Factory func(context.Context) (maa.CustomController, *maa.Controller, error)

// Target is the connected game: the controller factory, how long the start
// check may wait for a game still loading, and the record.
type Target struct {
	Factory Factory
	Settle  time.Duration
	Record  GameRecord
}

// PrepareTarget resolves GAME, finds or starts the game from the manifest
// through o.Launcher and picks the controller; a controller the recipe
// cannot use is refused before GAME is remembered or anything started.
func PrepareTarget(ctx context.Context, o Options, l *recipe.Loaded, c config.Config, rt maaext.Runtime) (Target, error) {
	o.defaults()
	t := Target{Settle: attachSettle, Record: GameRecord{ID: l.Game.ID}}
	if err := checkController(o, l); err != nil {
		return t, err
	}
	if l.Game.Platform == recipe.PlatformAndroid {
		if o.Game != "-" {
			o.Log("note: GAME is not used for an android recipe; the app must be open on the device")
		}
		t.Record.Device = o.Serial
		t.Factory = adbController(c, rt, o.Serial)
		return t, nil
	}
	exe, err := o.Games.Resolve(l.Game.ID, o.Game)
	if err != nil {
		return t, err
	}
	res, err := launch.Ensure(ctx, o.Launcher, launch.Spec{Executable: exe, WindowTitle: l.Game.WindowTitle, ProcessName: l.Game.ProcessName,
		Elevated: l.Game.Elevated, ClientSize: l.ClientSize, Timeout: o.LaunchTimeout,
		Log: o.Log})
	if err != nil {
		return t, err
	}
	w := res.Window
	t.Record = GameRecord{ID: l.Game.ID, Executable: exe, Window: w.Title, Process: w.Process, Launched: res.Launched, PID: w.PID}
	if res.Launched {
		t.Settle = max(time.Until(res.Deadline), attachSettle)
	}
	t.Factory = windowController(rt, w.Handle, l.Game.WindowTitle, o.Controller == "native")
	return t, nil
}

// windowController is Maa's Win32 controller on the window, or with native
// AliceLoop's Win32 driver (the elevated helper included) behind
// DriverController.
func windowController(rt maaext.Runtime, hwnd uintptr, title string, native bool) Factory {
	return func(ctx context.Context) (maa.CustomController, *maa.Controller, error) {
		// Controllers need the loaded library; loading registers nothing.
		if err := rt.Load(); err != nil {
			return nil, nil, err
		}
		if native {
			// InputMethod 1 sends foreground clicks (the cursor moved, a
			// real button event) through the elevated helper; the default
			// posts window messages, which a game ignores (Genshin,
			// 2026-10-28: C opened the menu, the tab clicks did nothing).
			return &maaext.DriverController{Driver: &win32.Driver{Title: title, Window: hwnd, InputMethod: 1}, Ctx: ctx}, nil, nil
		}
		ctrl, err := maa.NewWin32Controller(*(*unsafe.Pointer)(unsafe.Pointer(&hwnd)), maawin32.ScreencapPrintWindow, maawin32.InputPostMessage, maawin32.InputPostMessage)
		return nil, ctrl, err
	}
}

// adbController is Maa's ADB controller on the device.
func adbController(c config.Config, rt maaext.Runtime, serial string) Factory {
	return func(ctx context.Context) (maa.CustomController, *maa.Controller, error) {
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
