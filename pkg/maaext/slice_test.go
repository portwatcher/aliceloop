package maaext

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/bundle"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

// testRuntime loads the installed MaaFramework or skips. CGO-free CI has no
// native library, so these tests only run where `aliceloop runtime install`
// (or ALICELOOP_MAA_TEST_LIB) provides one.
func testRuntime(t *testing.T, logDir string) Runtime {
	t.Helper()
	r := DefaultRuntime()
	if lib := os.Getenv("ALICELOOP_MAA_TEST_LIB"); lib != "" {
		r.LibraryPath = lib
	}
	if res := os.Getenv("ALICELOOP_MAA_TEST_RESOURCE"); res != "" {
		r.ResourcePath = res
	}
	r.LogDir = logDir
	if err := r.Load(); err != nil {
		if errors.Is(err, ErrUnavailable) {
			t.Skipf("MaaFramework runtime not installed: %v", err)
		}
		t.Fatal(err)
	}
	if r.Resource() == "" {
		t.Skip("MaaFramework OCR resource bundle not installed")
	}
	return r
}

// cjkFace finds a system font with Chinese glyphs so Maa's OCR can read the
// simulator's labels, or skips.
func cjkFace(t *testing.T, size float64) font.Face {
	t.Helper()
	candidates := []string{os.Getenv("ALICELOOP_TEST_CJK_FONT")}
	switch runtime.GOOS {
	case "windows":
		dir := filepath.Join(os.Getenv("WINDIR"), "Fonts")
		candidates = append(candidates, filepath.Join(dir, "simhei.ttf"), filepath.Join(dir, "msyh.ttc"), filepath.Join(dir, "simsun.ttc"))
	case "darwin":
		candidates = append(candidates, "/System/Library/Fonts/PingFang.ttc", "/System/Library/Fonts/STHeiti Medium.ttc", "/Library/Fonts/Arial Unicode.ttf")
	default:
		candidates = append(candidates, "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc", "/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc", "/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc")
	}
	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if path == "" || err != nil {
			continue
		}
		var f *opentype.Font
		if c, err := opentype.ParseCollection(data); err == nil && c.NumFonts() > 0 {
			f, err = c.Font(0)
			if err != nil {
				continue
			}
		} else if f, err = opentype.Parse(data); err != nil {
			continue
		}
		face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
		if err == nil {
			return face
		}
	}
	t.Skip("no CJK font found; set ALICELOOP_TEST_CJK_FONT")
	return nil
}

// preferDecider ranks the candidate whose description names a label first,
// as an offline stand-in for a model; it counts its calls.
type preferDecider struct {
	label string
	calls int
}

func (d *preferDecider) Name() string { return "prefer" }
func (d *preferDecider) RankChoices(_ context.Context, _, _ string, choices []recipe.Choice) ([]decider.ScoredChoice, error) {
	d.calls++
	out := make([]decider.ScoredChoice, len(choices))
	for i, c := range choices {
		out[i] = decider.ScoredChoice{ChoiceID: c.ID, Probability: 0.1}
		if strings.Contains(c.Description, d.label) {
			out[i].Probability = 0.9
		}
	}
	return out, nil
}

func TestMenuChainRunsThroughMaaTasker(t *testing.T) {
	// ALICELOOP_TEST_EVIDENCE_DIR keeps the run's evidence for inspection.
	root := os.Getenv("ALICELOOP_TEST_EVIDENCE_DIR")
	if root == "" {
		root = t.TempDir()
	}
	run, err := evidence.Open(root, "menu_chain", evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	// Close before TempDir cleanup when the test skips; Windows cannot
	// remove an open events.jsonl.
	defer run.Close()
	rt := testRuntime(t, run.MaaLogDir())
	menu := sim.GenshinMenu()
	menu.Face = cjkFace(t, 20)

	dir := filepath.Join(t.TempDir(), "bundle")
	if err := bundle.MenuChain().Write(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := bundle.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	choose := &preferDecider{label: "角色"}
	components := &Components{Catalog: loaded.Catalog(), Decider: choose, Navigation: loaded, Resolvers: resolver.Chain{Last: resolver.Stop{}}}
	ctrl := &DriverController{Driver: menu, Ctx: ctx}
	s, err := Open(SessionOptions{Runtime: rt, Bundles: []string{dir}, Custom: ctrl, Components: components, Recorder: run})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	task, err := s.Run(ctx, loaded.Entry)
	if werr := run.WriteJSON("task.json", task); werr != nil {
		t.Error(werr)
	}
	if cerr := run.Close(); cerr != nil {
		t.Error(cerr)
	}
	visits, taps := menu.Visits()
	t.Logf("Maa %s; visits %v; taps %d; evidence %s", Version(), visits, taps, run.Dir)
	if err != nil {
		t.Fatalf("task: %v (controller: %v)\n%s", err, ctrl.LastError(), eventsTail(t, run.Dir))
	}
	if got := visits[len(visits)-1]; got != "teleported" {
		t.Fatalf("ended on %s", got)
	}
	for _, page := range []string{"purchase", "spent", "bag"} {
		if slices.Contains(visits, page) {
			t.Fatalf("visited %s: %v", page, visits)
		}
	}
	if !slices.Equal(visits, []string{"main", "character", "artifacts", "recommend", "source", "teleported"}) {
		t.Fatalf("visits %v", visits)
	}
	if choose.calls != 1 {
		t.Fatalf("decider calls %d, want exactly the one two-candidate decision", choose.calls)
	}
	kinds := eventKinds(t, run.Dir)
	for _, want := range []string{"AliceRequire:ok", "AliceDecide:ok", "AliceScreen:ok", "maa.recognition:ok", "maa.action:ok"} {
		if kinds[want] == 0 {
			t.Errorf("no %s event; saw %v", want, kinds)
		}
	}
	if frames, _ := os.ReadDir(filepath.Join(run.Dir, "frames")); len(frames) == 0 {
		t.Error("the teleport authorization frame was not saved")
	}
}

// An ambiguous irreversible target is refused on the authorization frame;
// the node fails, on_error hands the blocker to the resolver chain, and the
// unattended last resolver stops the task without any teleport input.
func TestMenuChainRefusesAnAmbiguousTeleport(t *testing.T) {
	root := t.TempDir()
	run, err := evidence.Open(root, "menu_chain", evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close()
	rt := testRuntime(t, run.MaaLogDir())
	menu := sim.GenshinMenu()
	menu.Face = cjkFace(t, 20)
	menu.Pages["source"] = append(menu.Pages["source"], sim.MenuButton{Text: "传送", X: 120, Y: 300, To: "teleported"})
	dir := filepath.Join(t.TempDir(), "bundle")
	if err := bundle.MenuChain().Write(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := bundle.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	components := &Components{Catalog: loaded.Catalog(), Decider: &preferDecider{label: "角色"}, Navigation: loaded, Resolvers: resolver.Chain{Last: resolver.Stop{}}}
	s, err := Open(SessionOptions{Runtime: rt, Bundles: []string{dir}, Custom: &DriverController{Driver: menu, Ctx: ctx}, Components: components, Recorder: run})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	task, err := s.Run(ctx, loaded.Entry)
	visits, _ := menu.Visits()
	if err == nil || task.Success || slices.Contains(visits, "teleported") {
		t.Fatalf("ambiguous teleport was not refused: err=%v visits=%v", err, visits)
	}
	kinds := eventKinds(t, run.Dir)
	if kinds["AliceRequire:fail"] == 0 || kinds["AliceResolve:fail"] == 0 || kinds["AliceRequire:ok"] != 0 {
		t.Fatalf("events %v", kinds)
	}
}

func eventKinds(t *testing.T, dir string) map[string]int {
	f, err := os.Open(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string]int{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var e evidence.Event
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			key := e.Kind + ":fail"
			if e.OK {
				key = e.Kind + ":ok"
			}
			out[key]++
		}
	}
	return out
}

func eventsTail(t *testing.T, dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) > 25 {
		lines = lines[len(lines)-25:]
	}
	return strings.Join(lines, "\n")
}
