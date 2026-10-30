package webui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/runrecipe"
)

// nativeRuntime is the installed MaaFramework with its OCR models, or a
// skip.
func nativeRuntime(t *testing.T) maaext.Runtime {
	t.Helper()
	rt := maaext.DefaultRuntime()
	if lib := os.Getenv("ALICELOOP_MAA_TEST_LIB"); lib != "" {
		rt.LibraryPath = lib
	}
	if res := os.Getenv("ALICELOOP_MAA_TEST_RESOURCE"); res != "" {
		rt.ResourcePath = res
	}
	if err := rt.Load(); err != nil {
		if errors.Is(err, maaext.ErrUnavailable) {
			t.Skipf("MaaFramework runtime not installed: %v", err)
		}
		t.Fatal(err)
	}
	if rt.Resource() == "" {
		t.Skip("MaaFramework OCR resource not installed")
	}
	return rt
}

// menuRecipe is the simulator's menu chain as a manifest with one entry;
// the main page's AliceDecide becomes its 角色 step, because a run calls
// no model.
func menuRecipe(t *testing.T, dir string) {
	t.Helper()
	r := recipe.MenuChain()
	nodes := r.Nodes[:0]
	for _, n := range r.Nodes {
		if n.Name == "Decide.Main" {
			continue
		}
		for i := range n.Next {
			if n.Next[i].Node == "Decide.Main" {
				n.Next[i].Node = "Tap.Character"
			}
		}
		nodes = append(nodes, n)
	}
	r.Nodes = nodes
	r.Entries = []recipe.Entry{{Name: "Start", Description: "main menu to the domain's teleport", Timeout: "2m"}}
	if err := r.Write(dir); err != nil {
		t.Fatal(err)
	}
}

// The console runs the menu chain in the simulator through Maa: the start
// check classifies the main menu, the entry passes, and the judged frames
// and events stream to the page.
func TestNativeRunOnTheSimulator(t *testing.T) {
	rt := nativeRuntime(t)
	face, err := sim.SystemCJKFace(20, os.Getenv("ALICELOOP_TEST_CJK_FONT"))
	if err != nil {
		t.Skip(err)
	}
	c := newConsole(t)
	c.s.Examples = t.TempDir()
	menuRecipe(t, filepath.Join(c.s.Examples, "menu_chain"))
	menu := sim.GenshinMenu()
	menu.Face = face
	c.s.RunFunc = func(ctx context.Context, req RunRequest, h RunHooks) (runrecipe.Record, error) {
		l, err := runrecipe.Load(req.Dir)
		if err != nil {
			return runrecipe.Record{}, err
		}
		p := &runrecipe.Prepared{Options: runrecipe.Options{Root: c.s.runsRoot(), StopOnBlocker: req.StopOnBlocker, Log: h.Log, Notify: h.Notify, Controller: "sim"},
			Dir: req.Dir, Loaded: l, Runtime: rt, Target: runrecipe.Target{Settle: 5 * time.Second, Record: runrecipe.GameRecord{ID: l.Game.ID},
				Factory: func(ctx context.Context) (maa.CustomController, *maa.Controller, error) {
					return &maaext.DriverController{Driver: menu, Ctx: ctx}, nil, nil
				}}}
		if p.Plan.Steps, err = maaext.StepsFromRecipe(l); err != nil {
			return runrecipe.Record{}, err
		}
		p.Plan.StartScreens, p.Plan.StartSettle = l.Game.StartScreens(), p.Target.Settle
		return p.Run(ctx, func(seq *evidence.Run) { h.Opened(seq.Dir) })
	}
	var st runStatus
	if code := c.do("POST", "/api/runs", map[string]any{"recipe": "example:menu_chain", "game": writeExe(t, "sim.exe")}, &st); code != 200 {
		t.Fatalf("start: %d", code)
	}
	events := c.stream("/api/runs/"+st.ID+"/events", 3*time.Minute)
	frames, screens := 0, map[string]bool{}
	for _, ev := range events {
		var re runEvent
		switch ev.Type {
		case "frame":
			frames++
		case "event":
			json.Unmarshal(ev.Data, &re)
			if re.Screen != "" {
				screens[re.Screen] = true
			}
		}
	}
	id := st.ID
	st = runStatus{}
	c.do("GET", "/api/runs/"+id, nil, &st)
	if st.State != statePassed || st.Entries[0].State != "passed" || st.Report.Start == nil || st.Report.Start.Screen != "main" {
		t.Fatalf("run: %s", mustJSON(st))
	}
	if frames == 0 || !screens["main"] {
		t.Fatalf("%d frames, screens %v", frames, screens)
	}
	if visits, _ := menu.Visits(); visits[len(visits)-1] != "teleported" {
		t.Fatalf("visits %v", visits)
	}
	var png []byte
	if code := c.do("GET", "/api/runs/"+st.ID+"/frames/1.png", nil, &png); code != 200 {
		t.Fatalf("frame: %d", code)
	}
}

// The Build page's dry run is the real harness on the simulator with the
// scripted model at $0, started through the console.
func TestNativeDryRunBuild(t *testing.T) {
	rt := nativeRuntime(t)
	if _, err := sim.SystemCJKFace(20, os.Getenv("ALICELOOP_TEST_CJK_FONT")); err != nil {
		t.Skip(err)
	}
	c := newConsole(t)
	c.s.LoadConfig = func() (config.Config, config.Sources, error) {
		return config.Config{RuntimeDir: rt.RuntimeDir, MAALibPath: rt.LibraryPath, MAAResourcePath: rt.ResourcePath}, config.Sources{}, nil
	}
	// The console's dry run asks the page for the executable unless the
	// game step gave one; any existing file answers it.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var st buildStatus
	if code := c.do("POST", "/api/cooks", map[string]any{"dry_run": true, "game": exe}, &st); code != 200 || !st.DryRun {
		t.Fatalf("start: %d %+v", code, st)
	}
	events := c.stream("/api/cooks/"+st.ID+"/events", 5*time.Minute)
	var last buildStatus
	for _, ev := range events {
		if ev.Type == "status" {
			json.Unmarshal(ev.Data, &last)
		}
	}
	if last.State != harness.StatusVerified || last.Counters.SpentUSD <= 0 {
		t.Fatalf("dry run: %+v", last)
	}
	var preview struct {
		Report harness.Report `json:"report"`
		Images []harness.ImageInfo
	}
	if code := c.do("GET", "/api/cooks/"+last.ID+"/recipe", nil, &preview); code != 200 || !preview.Report.Verified || len(preview.Images) == 0 {
		t.Fatalf("preview: %d %+v", code, preview)
	}
}

// The page's dry run: no game given, so the executable question comes to
// the page and is answered there; a dropped text goes into the session as
// the harness types it, while the base recipe and the image stay out of
// the script's way.
func TestNativeDryRunAsksThePage(t *testing.T) {
	rt := nativeRuntime(t)
	if _, err := sim.SystemCJKFace(20, os.Getenv("ALICELOOP_TEST_CJK_FONT")); err != nil {
		t.Skip(err)
	}
	c := newConsole(t)
	c.s.LoadConfig = func() (config.Config, config.Sources, error) {
		return config.Config{RuntimeDir: rt.RuntimeDir, MAALibPath: rt.LibraryPath, MAAResourcePath: rt.ResourcePath}, config.Sources{}, nil
	}
	stage, img := c.putItem("", map[string][]byte{"menu.png": pngBytes(t, 32, 18)})
	_, txt := c.putItem(stage, map[string][]byte{"notes.txt": []byte("skip the lottery")})
	var st buildStatus
	if code := c.do("POST", "/api/cooks", map[string]any{"dry_run": true, "task": "typed on the page", "attachments": []string{"example:zzz_daily"},
		"staged": []string{img.Attachments[0].Ref, txt.Attachments[0].Ref}}, &st); code != 200 {
		t.Fatalf("start: %d %+v", code, st)
	}
	deadline := time.Now().Add(time.Minute)
	for {
		c.do("GET", "/api/cooks/"+st.ID, nil, &st)
		if st.Question != nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if st.Question == nil || st.Question.Questions[0].Kind != "path" {
		t.Fatalf("no executable question: %+v", st)
	}
	exe, _ := os.Executable()
	var e map[string]any
	if code := c.do("POST", "/api/cooks/"+st.ID+"/answer", map[string]any{"round": st.Question.Round, "answers": []map[string]any{{"id": st.Question.Questions[0].ID, "text": exe}}}, &e); code != 200 {
		t.Fatalf("answer: %d %v", code, e)
	}
	var last buildStatus
	for _, ev := range c.stream("/api/cooks/"+st.ID+"/events", 5*time.Minute) {
		if ev.Type == "status" {
			json.Unmarshal(ev.Data, &last)
		}
	}
	if last.State != harness.StatusVerified {
		t.Fatalf("dry run: %+v", last)
	}
	s, err := harness.LoadSession(last.SessionDir)
	if err != nil || len(s.Attachments) != 1 || s.From != nil || !strings.Contains(s.TaskBook, "typed on the page") || !strings.Contains(s.TaskBook, "skip the lottery") {
		t.Fatalf("session %v %+v", err, s)
	}
}
