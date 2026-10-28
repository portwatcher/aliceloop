package maabackend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

// testRuntime loads the installed MaaFramework or skips: CGO-free CI has
// no native library.
func testRuntime(t *testing.T) maaext.Runtime {
	t.Helper()
	r := maaext.DefaultRuntime()
	if lib := os.Getenv("ALICELOOP_MAA_TEST_LIB"); lib != "" {
		r.LibraryPath = lib
	}
	if res := os.Getenv("ALICELOOP_MAA_TEST_RESOURCE"); res != "" {
		r.ResourcePath = res
	}
	if err := r.Load(); err != nil {
		if errors.Is(err, maaext.ErrUnavailable) {
			t.Skipf("MaaFramework runtime not installed: %v", err)
		}
		t.Fatal(err)
	}
	if r.Resource() == "" {
		t.Skip("MaaFramework OCR resource not installed")
	}
	return r
}

// TestDryRunScriptEndsVerifiedThroughMaa is `aliceloop build --dry-run`:
// the scripted model builds the simulator's menu chain through Maa's OCR,
// probes and Tasker, and the build ends verified.
func TestDryRunScriptEndsVerifiedThroughMaa(t *testing.T) {
	rt := testRuntime(t)
	face, err := sim.SystemCJKFace(20, os.Getenv("ALICELOOP_TEST_CJK_FONT"))
	if err != nil {
		t.Skip(err)
	}
	menu := sim.GenshinMenu()
	menu.Face = face
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	backend := &Backend{Runtime: rt, NewController: func(ctx context.Context, title string) (maa.CustomController, *maa.Controller, error) {
		if !strings.Contains("sim", title) {
			return nil, nil, errors.New("no such window")
		}
		return &maaext.DriverController{Driver: menu, Ctx: ctx}, nil, nil
	}}
	defer backend.Close()
	server, err := harness.StartScript(harness.MenuChainScript())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	tmp := t.TempDir()
	exe := filepath.Join(tmp, "sim.exe")
	os.WriteFile(exe, []byte("MZ"), 0o600)
	guard, err := spend.Open(filepath.Join(tmp, "spend.json"), 50)
	if err != nil {
		t.Fatal(err)
	}
	caps := harness.DefaultCaps()
	caps.BudgetUSD = 50
	var log strings.Builder
	dir := filepath.Join(tmp, "menu_chain")
	b, err := harness.Open(harness.Options{Root: filepath.Join(tmp, "builds"), RecipeDir: dir, TaskBook: "Teleport to the domain.",
		Backend: backend, Model: harness.Endpoint{BaseURL: server.URL, Model: "gpt-6-astra", API: "responses"}, Guard: guard, Caps: caps,
		Clarifier: clarify.Scripted{Answers: map[string]clarify.Answer{"exe": {Text: exe}}}, Games: &harness.GameStore{Path: filepath.Join(tmp, "games.json")},
		Launcher: harness.NoLauncher{}, Out: &log})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	status, err := b.Run(ctx)
	t.Log(log.String())
	if err != nil || status != harness.StatusVerified {
		t.Fatalf("status %s (%v): %s", status, err, b.S.Reason)
	}
	if _, err := recipe.Load(dir); err != nil {
		t.Fatal(err)
	}
	if visits, _ := menu.Visits(); visits[len(visits)-1] != "teleported" {
		t.Fatalf("visits %v", visits)
	}
}
