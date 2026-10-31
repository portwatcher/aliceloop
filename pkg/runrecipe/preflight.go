package runrecipe

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"

	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/deps"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Preflight checks what a run of the loaded recipe needs before it touches
// the game: the MaaFramework runtime loads, the OCR models and the
// classifier models its classify nodes name are present (deps.ForRecipe,
// or o.Deps), and the recipe's controller can be used here (the platform,
// --adb, --controller, and ADB for an android recipe). A
// failure starts nothing, shows no permission prompt and remembers no game
// path; a missing dependency says how to install it.
func Preflight(ctx context.Context, o Options, l *recipe.Loaded, c config.Config) error {
	o.defaults()
	list := o.Deps
	if list == nil {
		list = deps.ForRecipe(c, l.Recipe.ClassifierModels())
	}
	if err := deps.Require(ctx, list); err != nil {
		return err
	}
	if err := checkController(o, l); err != nil {
		return err
	}
	if l.Game.Platform == recipe.PlatformAndroid {
		if c.ADBPath == "" {
			return fmt.Errorf("recipe %s targets android and adb_path is empty: set adb_path (or ALICELOOP_ADB_PATH) to the adb executable", l.Name)
		}
		if _, err := exec.LookPath(c.ADBPath); err != nil {
			return fmt.Errorf("recipe %s targets android and adb_path %s is not an executable (%v): install the Android platform tools or set adb_path (or ALICELOOP_ADB_PATH) to adb", l.Name, c.ADBPath, err)
		}
	}
	return nil
}

// checkController refuses a controller the recipe's platform or this host
// cannot use, before anything is started or remembered.
func checkController(o Options, l *recipe.Loaded) error {
	if l.Game.Platform == recipe.PlatformAndroid {
		if o.Serial == "" {
			return fmt.Errorf("recipe %s targets android: pass --adb SERIAL", l.Name)
		}
		if o.ControllerSet && o.Controller == "native" {
			return errors.New("an android recipe runs through Maa's ADB controller; leave --controller out")
		}
		return nil
	}
	if o.Serial != "" {
		return fmt.Errorf("recipe %s targets %s; --adb is for android recipes", l.Name, l.Game.Platform)
	}
	if runtime.GOOS != "windows" {
		return fmt.Errorf("recipe %s targets windows; this host is %s", l.Name, runtime.GOOS)
	}
	if o.Controller == "maa" && l.Game.Elevated && !win32.ProcessElevated() {
		return errors.New("Maa's Win32 controller cannot send input to an elevated game from an unelevated process: use --controller native (the elevated helper) or run AliceLoop as administrator")
	}
	return nil
}
