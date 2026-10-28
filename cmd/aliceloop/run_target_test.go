package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// isolatedHome points ~/.aliceloop (the library, games.json) at a test
// directory.
func isolatedHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	return filepath.Join(home, ".aliceloop")
}

func TestRunParsesFlagsAnywhere(t *testing.T) {
	o, err := parseRun([]string{"--entry", "Start:30s", "game.exe", "--stop-on-blocker=false", "examples/zzz_daily", "--controller", "maa", "--launch-timeout", "90s"})
	if err != nil {
		t.Fatal(err)
	}
	if o.game != "game.exe" || o.recipe != "examples/zzz_daily" || o.stopOnBlocker || o.controller != "maa" || !o.controllerSet ||
		o.launchTimeout != 90*time.Second || len(o.entries) != 1 {
		t.Fatalf("options %+v", o)
	}
	o, err = parseRun([]string{"-", "zzz_daily"})
	if err != nil || o.game != "-" || !o.stopOnBlocker || o.controller != defaultController() || o.controllerSet || o.launchTimeout != 3*time.Minute {
		t.Fatalf("defaults %+v %v", o, err)
	}
	for _, args := range [][]string{{"zzz_daily"}, {"-", "a", "b"}, {"-", "a", "--controller", "adb"}, {"-", "a", "--launch-timeout", "0s"}, {"-", "a", "--window", "x"}} {
		if _, err := parseRun(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

// RECIPE is a directory, a .zip unpacked for the run, or an installed name.
func TestRunResolvesTheRecipe(t *testing.T) {
	isolatedHome(t)
	src := filepath.Join("..", "..", "examples", "zzz_daily")
	if dir, cleanup, err := resolveRecipe(src, library()); err != nil || dir != src {
		t.Fatalf("directory: %q %v", dir, err)
	} else {
		cleanup()
	}
	archive := filepath.Join(t.TempDir(), "zzz.zip")
	if err := recipeCommand([]string{"pack", src, "-o", archive}); err != nil {
		t.Fatal(err)
	}
	dir, cleanup, err := resolveRecipe(archive, library())
	if err != nil {
		t.Fatal(err)
	}
	if l, err := recipe.Load(dir); err != nil || l.Name != "zzz_daily" {
		t.Fatalf("zip: %v", err)
	}
	cleanup()
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("the unpacked zip outlived the run")
	}
	if _, _, err := resolveRecipe("zzz_daily", library()); err == nil {
		t.Fatal("an uninstalled name resolved")
	}
	if err := recipeCommand([]string{"install", archive}); err != nil {
		t.Fatal(err)
	}
	if dir, _, err := resolveRecipe("zzz_daily", library()); err != nil || dir != filepath.Join(library().Root, "zzz_daily") {
		t.Fatalf("installed: %q %v", dir, err)
	}
	if err := recipeCommand([]string{"install", archive}); err == nil {
		t.Fatal("reinstalled without --force")
	}
	if err := recipeCommand([]string{"install", "--force", archive}); err != nil {
		t.Fatal(err)
	}
	if err := recipeCommand([]string{"list"}); err != nil {
		t.Fatal(err)
	}
	if err := recipeCommand([]string{"remove", "zzz_daily"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"pack"}, {"list", "x"}, {"remove"}, {"frobnicate", "x"}, {}} {
		if err := recipeCommand(args); err == nil {
			t.Errorf("recipe %v accepted", args)
		}
	}
}

// The target is refused before anything is started: no remembered game,
// --adb for a Windows game, an Android recipe without --adb, Maa's
// controller on an elevated game from an unelevated process.
func TestRunRefusesATargetItCannotDrive(t *testing.T) {
	isolatedHome(t)
	l, err := recipe.Load(filepath.Join("..", "..", "examples", "zzz_daily"))
	if err != nil {
		t.Fatal(err)
	}
	try := func(l *recipe.Loaded, args ...string) error {
		o, err := parseRun(args)
		if err != nil {
			t.Fatal(err)
		}
		_, err = prepareTarget(context.Background(), o, l, config.Config{}, maaext.Runtime{})
		return err
	}
	if err := try(l, "-", "zzz_daily", "--adb", "emulator-5554"); err == nil || !strings.Contains(err.Error(), "android") {
		t.Fatalf("--adb on windows: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := try(l, "-", "zzz_daily"); err == nil || !strings.Contains(err.Error(), "targets windows") {
			t.Fatalf("windows recipe elsewhere: %v", err)
		}
	} else {
		if err := try(l, "-", "zzz_daily"); err == nil || !strings.Contains(err.Error(), "give the game's path once") {
			t.Fatalf("nothing remembered: %v", err)
		}
		if err := try(l, filepath.Join(t.TempDir(), "missing.exe"), "zzz_daily"); err == nil {
			t.Fatal("a missing executable was accepted")
		}
		exe := filepath.Join(t.TempDir(), "ZenlessZoneZero.exe")
		if err := os.WriteFile(exe, []byte("MZ"), 0o644); err != nil {
			t.Fatal(err)
		}
		if !win32.ProcessElevated() {
			if err := try(l, exe, "zzz_daily", "--controller", "maa"); err == nil || !strings.Contains(err.Error(), "elevated") {
				t.Fatalf("maa on an elevated game: %v", err)
			}
		}
		if got, _ := games().Remembered("zenless_zone_zero"); got != exe {
			t.Fatalf("the given path was not remembered: %q", got)
		}
	}
	android := *l
	android.Game.Platform = recipe.PlatformAndroid
	if err := try(&android, "-", "zzz_daily"); err == nil || !strings.Contains(err.Error(), "--adb") {
		t.Fatalf("android without --adb: %v", err)
	}
	if err := try(&android, "-", "zzz_daily", "--adb", "emulator-5554", "--controller", "native"); err == nil {
		t.Fatal("android with the native controller")
	}
	if err := try(&android, "-", "zzz_daily", "--adb", "emulator-5554"); err != nil {
		t.Fatalf("android: %v", err)
	}
}
