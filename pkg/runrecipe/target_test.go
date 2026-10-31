package runrecipe

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/agent"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/harness"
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

// RECIPE is a directory, a .zip unpacked for the run, or an installed name.
func TestRunResolvesTheRecipe(t *testing.T) {
	isolatedHome(t)
	src := filepath.Join("..", "..", "examples", "zzz_daily")
	if dir, cleanup, err := ResolveRecipe(src, Library()); err != nil || dir != src {
		t.Fatalf("directory: %q %v", dir, err)
	} else {
		cleanup()
	}
	archive := filepath.Join(t.TempDir(), "zzz.zip")
	pack(t, src, archive)
	dir, cleanup, err := ResolveRecipe(archive, Library())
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
	if _, _, err := ResolveRecipe("zzz_daily", Library()); err == nil {
		t.Fatal("an uninstalled name resolved")
	}
	if _, err := Library().Install(archive, false); err != nil {
		t.Fatal(err)
	}
	if dir, _, err := ResolveRecipe("zzz_daily", Library()); err != nil || dir != filepath.Join(Library().Root, "zzz_daily") {
		t.Fatalf("installed: %q %v", dir, err)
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
	try := func(l *recipe.Loaded, o Options) error {
		_, err := PrepareTarget(context.Background(), o, l, config.Config{}, maaext.Runtime{})
		return err
	}
	if err := try(l, Options{Game: "-", Serial: "emulator-5554"}); err == nil || !strings.Contains(err.Error(), "android") {
		t.Fatalf("--adb on windows: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := try(l, Options{Game: "-"}); err == nil || !strings.Contains(err.Error(), "targets windows") {
			t.Fatalf("windows recipe elsewhere: %v", err)
		}
	} else {
		if err := try(l, Options{Game: "-"}); err == nil || !strings.Contains(err.Error(), "give the game's path once") {
			t.Fatalf("nothing remembered: %v", err)
		}
		if err := try(l, Options{Game: filepath.Join(t.TempDir(), "missing.exe")}); err == nil {
			t.Fatal("a missing executable was accepted")
		}
		exe := filepath.Join(t.TempDir(), "ZenlessZoneZero.exe")
		if err := os.WriteFile(exe, []byte("MZ"), 0o644); err != nil {
			t.Fatal(err)
		}
		if !win32.ProcessElevated() {
			if err := try(l, Options{Game: exe, Controller: "maa", ControllerSet: true}); err == nil || !strings.Contains(err.Error(), "elevated") {
				t.Fatalf("maa on an elevated game: %v", err)
			}
		}
		if got, _ := Games().Remembered("zenless_zone_zero"); got != "" {
			t.Fatalf("a refused target remembered its path: %q", got)
		}
	}
	android := *l
	android.Game.Platform = recipe.PlatformAndroid
	if err := try(&android, Options{Game: "-"}); err == nil || !strings.Contains(err.Error(), "--adb") {
		t.Fatalf("android without --adb: %v", err)
	}
	if err := try(&android, Options{Game: "-", Serial: "emulator-5554", Controller: "native", ControllerSet: true}); err == nil {
		t.Fatal("android with the native controller")
	}
	if err := try(&android, Options{Game: "-", Serial: "emulator-5554"}); err != nil {
		t.Fatalf("android: %v", err)
	}
}

func pack(t *testing.T, dir, archive string) {
	t.Helper()
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := recipe.Pack(dir, f); err != nil {
		t.Fatal(err)
	}
}

// run.json carries the digest of the recipe.json that ran, and a cook
// reads the record back without importing this package
// (harness.ReadRunSummary).
func TestRecordCarriesTheRecipeDigest(t *testing.T) {
	src := filepath.Join("..", "..", "examples", "zzz_daily")
	raw, err := os.ReadFile(filepath.Join(src, recipe.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if got := RecipeDigest(src); got != recipe.Hash(raw) || len(got) != 64 {
		t.Fatalf("digest %q", got)
	}
	if got := RecipeDigest(t.TempDir()); got != "" {
		t.Fatalf("digest of no recipe %q", got)
	}
	rec := Record{Recipe: "zzz_daily", RecipeDir: src, RecipeDigest: RecipeDigest(src), Game: GameRecord{ID: "zenless_zone_zero"}, Started: "2026-10-31T10:15:00+08:00",
		PlanReport: maaext.PlanReport{Start: &maaext.StartOutcome{Want: []string{"city"}, Screen: "city", Accepted: true},
			Entries: []maaext.StepOutcome{{Index: 0, Name: "Video", Pass: 1, Outcome: maaext.OutcomeFailed, Error: "Video failed",
				Report: &agent.RunReport{RunID: "01-Video-1", FailedNode: "Video.Open", FailedKind: "AliceRequire", FailedText: "no box"}}}}}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "run.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := harness.ReadRunSummary(dir)
	if err != nil || s.RecipeDigest != recipe.Hash(raw) || s.Game.ID != "zenless_zone_zero" || s.Start == nil || s.Start.Screen != "city" ||
		len(s.Entries) != 1 || s.Entries[0].Report == nil || s.Entries[0].Report.FailedNode != "Video.Open" || s.Entries[0].Outcome != "failed" {
		t.Fatalf("summary %+v: %v", s, err)
	}
}
