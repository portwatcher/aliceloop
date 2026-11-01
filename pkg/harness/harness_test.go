package harness

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/agent"
	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

type fixture struct {
	t       *testing.T
	root    string
	dir     string
	ledger  string
	exe     string
	fake    *fakeBackend
	server  *ScriptServer
	games   *GameStore
	answers clarify.Clarifier
	log     strings.Builder
	// atts are the files given with the task.
	atts []Attachment
}

func newFixture(t *testing.T, steps []ScriptStep) *fixture {
	t.Helper()
	tmp := t.TempDir()
	f := &fixture{t: t, root: filepath.Join(tmp, "cooks"), dir: filepath.Join(tmp, "menu_chain"), ledger: filepath.Join(tmp, "spend.json"),
		exe: filepath.Join(tmp, "Sim.exe"), fake: newFake(), games: &GameStore{Path: filepath.Join(tmp, "games.json")}}
	if err := os.WriteFile(f.exe, []byte("MZ"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.answers = clarify.Scripted{Answers: map[string]clarify.Answer{"exe": {Text: f.exe}}}
	server, err := StartScript(steps)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	f.server = server
	return f
}

func (f *fixture) open(caps Caps, budget float64, resume, api string) *Build {
	f.t.Helper()
	caps.BudgetUSD = budget
	guard, err := spend.Open(f.ledger, budget)
	if err != nil {
		f.t.Fatal(err)
	}
	b, err := Open(Options{Root: f.root, RecipeDir: f.dir, TaskBook: "Teleport to the domain through the menu.", Attachments: f.atts, Backend: f.fake,
		Model: Endpoint{BaseURL: f.server.URL, Model: "gpt-6-astra", API: api}, Guard: guard, Caps: caps,
		Clarifier: f.answers, Games: f.games, Launcher: NoLauncher{}, Out: &f.log, Resume: resume})
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { b.Close() })
	b.settle = 0
	return b
}

func TestMenuChainScriptEndsVerified(t *testing.T) {
	for _, api := range []string{"responses", "chat_completions"} {
		t.Run(api, func(t *testing.T) {
			f := newFixture(t, MenuChainScript())
			b := f.open(DefaultCaps(), 50, "", api)
			status, err := b.Run(context.Background())
			if err != nil || status != StatusVerified {
				t.Fatalf("status %s (%v): %s\n%s", status, err, b.S.Reason, f.log.String())
			}
			if _, err := recipe.Load(f.dir); err != nil {
				t.Fatal(err)
			}
			visits, _ := f.fake.menu.Visits()
			if visits[len(visits)-1] != "teleported" || slices.Contains(visits, "purchase") {
				t.Fatalf("visits %v", visits)
			}
			var rec CookRecord
			raw, err := os.ReadFile(filepath.Join(f.dir, RecordFile))
			if err != nil || json.Unmarshal(raw, &rec) != nil || rec.Status != StatusVerified || rec.Passes["Start"].Run == "" || len(rec.Open) != 0 {
				t.Fatalf("cook.json %s: %v", raw, err)
			}
			if exe, _ := f.games.Get("simulator"); exe != f.exe {
				t.Fatalf("games.json has %q", exe)
			}
			if b.S.Counters.SpentUSD <= 0 || b.S.Counters.Inputs != 8 {
				t.Fatalf("counters %+v", b.S.Counters)
			}
			if !strings.Contains(f.log.String(), "r16 #0019 test_node") {
				t.Fatalf("log:\n%s", f.log.String())
			}
		})
	}
}

func TestCapStopsMidRoundAndResumeFinishes(t *testing.T) {
	f := newFixture(t, MenuChainScript())
	caps := DefaultCaps()
	caps.MaxToolCalls = 8
	b := f.open(caps, 50, "", "responses")
	status, err := b.Run(context.Background())
	if err != nil || status != StatusCapped || b.S.Cap != CapToolCalls {
		t.Fatalf("status %s/%s (%v)", status, b.S.Cap, err)
	}
	// Round 6 asked for a screenshot and a test_node; the cap stopped it
	// after the screenshot.
	r := b.S.Rounds[5]
	if len(b.S.Rounds) != 6 || len(r.Calls) != 2 || r.Calls[0].Refused || !r.Calls[1].Refused {
		t.Fatalf("round 6 calls %+v", r.Calls)
	}
	dir := b.Dir
	b.Close()
	latest, err := LatestSession(f.root, "menu_chain")
	if err != nil || latest != dir {
		t.Fatalf("latest %s, %v", latest, err)
	}
	// A new process: the session comes from disk, images too.
	f.fake = &fakeBackend{menu: f.fake.menu, frames: f.fake.frames}
	caps.MaxToolCalls = 200
	b = f.open(caps, 50, dir, "responses")
	if b.S.Counters.Invocations != 2 || len(b.S.Images) != 2 || b.S.StartScreenSeen == "" {
		t.Fatalf("resumed session %+v, %d images", b.S.Counters, len(b.S.Images))
	}
	status, err = b.Run(context.Background())
	if err != nil || status != StatusVerified {
		t.Fatalf("resumed status %s (%v): %s\n%s", status, err, b.S.Reason, f.log.String())
	}
	if b.S.Counters.ToolCalls < 25 {
		t.Fatalf("calls %d", b.S.Counters.ToolCalls)
	}
}

func TestSpendGuardRefusesARequestOverBudget(t *testing.T) {
	f := newFixture(t, MenuChainScript())
	b := f.open(DefaultCaps(), 0.0001, "", "responses")
	status, err := b.Run(context.Background())
	if err != nil || status != StatusCapped || b.S.Cap != CapBudget || f.server.Requests() != 0 {
		t.Fatalf("status %s/%s (%v), %d requests sent", status, b.S.Cap, err, f.server.Requests())
	}
	if !strings.Contains(b.S.Reason, "budget") {
		t.Fatalf("reason %q", b.S.Reason)
	}
}

// call runs one tool directly, as a model reply would.
func call(t *testing.T, b *Build, name string, args any) Call {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	c := Call{ID: name, Seq: b.S.lastCall() + 1, Name: name, Args: string(raw)}
	if err := b.execute(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	b.S.Rounds = append(b.S.Rounds, Round{N: len(b.S.Rounds) + 1, Calls: []Call{c}})
	return c
}

// started is a build with the main screen written and classified.
func started(t *testing.T) (*fixture, *Build) { return startedWith(t, nil) }

// startedWith is started with files given to the cook.
func startedWith(t *testing.T, atts []Attachment) (*fixture, *Build) {
	f := newFixture(t, nil)
	f.atts = atts
	b := f.open(DefaultCaps(), 50, "", "responses")
	steps := MenuChainScript()
	for _, step := range steps[:3] {
		for _, sc := range step.Calls {
			if c := call(t, b, sc.Name, sc.Args); c.Refused || c.Failed {
				t.Fatalf("%s: %s", sc.Name, c.Result)
			}
		}
	}
	return f, b
}

func TestInputToolsWaitForTheStartScreen(t *testing.T) {
	_, b := started(t)
	c := call(t, b, "click", ClickArgs{X: 66, Y: 96})
	if !c.Refused || !strings.Contains(c.Result, "disabled until") {
		t.Fatalf("click before the start screen: %s", c.Result)
	}
	c = call(t, b, "run_entry", RunEntryArgs{Entry: "Start", TimeoutS: 10, StopOnBlocker: true})
	if !c.Refused {
		t.Fatalf("run before the start screen: %s", c.Result)
	}
	// observe_only works before input is enabled.
	c = call(t, b, "run_entry", RunEntryArgs{Entry: "Start", TimeoutS: 10, ObserveOnly: true, StopOnBlocker: true})
	if c.Refused || c.Failed || !strings.Contains(c.Result, `"outcome":"passed"`) {
		t.Fatalf("observe-only run: %s", c.Result)
	}
}

func TestClickRefusesAnAvoidedLabel(t *testing.T) {
	_, b := started(t)
	steps := MenuChainScript()
	for _, step := range steps[3:6] {
		for _, sc := range step.Calls {
			if c := call(t, b, sc.Name, sc.Args); c.Refused || c.Failed {
				t.Fatalf("%s: %s", sc.Name, c.Result)
			}
		}
	}
	if b.S.StartScreenSeen == "" {
		t.Fatal("start screen not seen")
	}
	c := call(t, b, "click", ClickArgs{X: 510, Y: 26})
	if !c.Refused || !strings.Contains(c.Result, "补充树脂") {
		t.Fatalf("click on the purchase: %s", c.Result)
	}
	label := "背包"
	if c = call(t, b, "click", ClickArgs{X: 66, Y: 96, ExpectText: &label}); !c.Refused {
		t.Fatalf("click with the wrong expect_text: %s", c.Result)
	}
	if c = call(t, b, "key", KeyArgs{Key: "ESC"}); !c.Refused || !strings.Contains(c.Result, "visible") {
		t.Fatalf("key with an avoid label visible: %s", c.Result)
	}
	if visits, taps := b.backend.(*fakeBackend).menu.Visits(); taps != 0 || len(visits) != 1 {
		t.Fatalf("input reached the game: %v %d", visits, taps)
	}
}

// verify_assumptions cites live evidence: a run of this cook or a live image.
// A successful call proves nothing by itself, and an upload is not live.
func TestVerifyAssumptionsNeedLiveEvidence(t *testing.T) {
	_, b := inputReady(t)
	c := call(t, b, "recipe_patch", PatchArgs{Ops: []PatchOp{}, VerifyAssumptions: []VerifyArg{},
		Assumptions: []NewAssumption{{Assumption: "the menu opens with ESC", Reason: "from a guide", Verify: "press ESC"}}})
	if c.Refused || len(b.S.Assumptions) != 1 {
		t.Fatalf("assumption: %s", c.Result)
	}
	id := b.S.Assumptions[0].ID
	verify := func(evidence string) Call {
		return call(t, b, "recipe_patch", PatchArgs{Ops: []PatchOp{}, Assumptions: []NewAssumption{}, VerifyAssumptions: []VerifyArg{{ID: id, Evidence: evidence}}})
	}
	got := call(t, b, "recipe_get", RecipeGetArgs{Part: "summary"})
	if got.Refused || got.Failed {
		t.Fatalf("recipe_get: %s", got.Result)
	}
	if err := b.Upload(image.NewRGBA(image.Rect(0, 0, 32, 18)), "shot.png"); err != nil {
		t.Fatal(err)
	}
	if err := b.storeUploads(); err != nil {
		t.Fatal(err)
	}
	upload := b.S.Images[len(b.S.Images)-1]
	if upload.Live {
		t.Fatalf("upload %+v", upload)
	}
	for _, evidence := range []string{got.Evidence(), upload.ID, "no-such-run"} {
		if c := verify(evidence); !c.Refused || !b.S.Assumptions[0].Open() {
			t.Fatalf("%s closed the assumption: %s", evidence, c.Result)
		}
	}
	if c := verify("img-0002"); c.Refused || b.S.Assumptions[0].Open() {
		t.Fatalf("a live image: %s", c.Result)
	}
	b.S.Assumptions[0].Evidence = ""
	b.S.Runs = append(b.S.Runs, "run-1")
	if c := verify("run-1"); c.Refused || b.S.Assumptions[0].Open() {
		t.Fatalf("a run of this cook: %s", c.Result)
	}
}

func TestPatchRefusesInvalidAndUnmeasuredData(t *testing.T) {
	_, b := started(t)
	bad := patch(putNode(recipe.Node{Name: "Tap.X", Recognition: recipe.Recognition{Type: recipe.OCR, OCR: &recipe.OCRParams{Expected: []string{"^X$"}}},
		Action: recipe.Action{Type: recipe.Click}, Next: []recipe.Ref{{Node: "Missing"}}}))
	c := call(t, b, bad.Name, bad.Args)
	if !c.Refused || !strings.Contains(c.Result, "recipe.Validate") || !strings.Contains(c.Result, "Missing") {
		t.Fatalf("invalid patch: %s", c.Result)
	}
	roi := [4]int{30, 10, 120, 30}
	read := recipe.Node{Name: "Read.Title", Recognition: recipe.Recognition{Type: recipe.OCR, ROI: &roi, OCR: &recipe.OCRParams{}}, Action: recipe.Action{Type: recipe.DoNothing}}
	c = call(t, b, "recipe_patch", PatchArgs{Ops: []PatchOp{putNode(read)}, Assumptions: []NewAssumption{}, VerifyAssumptions: []VerifyArg{}})
	if !c.Refused || !strings.Contains(c.Result, "Read.Title/recognition.roi = 30,10,120,30") {
		t.Fatalf("unmeasured roi: %s", c.Result)
	}
	field := "Read.Title/recognition.roi"
	c = call(t, b, "recipe_patch", PatchArgs{Ops: []PatchOp{putNode(read)}, VerifyAssumptions: []VerifyArg{},
		Assumptions: []NewAssumption{{Field: &field, Assumption: "the title sits there", Reason: "seen in a guide", Verify: "ocr the roi"}}})
	if c.Refused || len(b.S.Assumptions) != 1 || !b.S.Assumptions[0].Open() {
		t.Fatalf("assumed roi: %s", c.Result)
	}
	if !slices.ContainsFunc(b.done().Open, func(s string) bool { return strings.Contains(s, "as-1") }) {
		t.Fatalf("open assumption does not block: %v", b.done().Open)
	}
	// Measuring it: an ocr with exactly that roi that hits on a live frame.
	c = call(t, b, "ocr", OCRArgs{Image: "img-0001", ROI: &roi, Expected: []string{}})
	if c.Refused || c.Failed || b.S.Measurements.Rects[rectKey(roi)] == "" {
		t.Fatalf("ocr: %s", c.Result)
	}
	roi2 := [4]int{30, 10, 121, 30}
	read.Recognition.ROI = &roi2
	c = call(t, b, "recipe_patch", PatchArgs{Ops: []PatchOp{putNode(read)}, Assumptions: []NewAssumption{}, VerifyAssumptions: []VerifyArg{}})
	if c.Refused {
		t.Fatalf("an open assumption on the field should cover a changed value: %s", c.Result)
	}
	c = call(t, b, "test_node", TestNodeArgs{Image: "img-0001", Nodes: []string{"Read.Title"}})
	if c.Refused || b.S.Assumptions[0].Open() {
		t.Fatalf("a live hit did not close the assumption: %s %+v", c.Result, b.S.Assumptions)
	}
}

func TestSessionFileRoundTrips(t *testing.T) {
	_, b := started(t)
	if err := b.S.save(b.Dir); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSession(b.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != b.S.ID || len(s.Images) != 1 || s.Window != "sim" || s.Measurements.Sizes["640x360"] == "" {
		t.Fatalf("session %+v", s)
	}
	raw, _ := os.ReadFile(filepath.Join(b.Dir, "tools.jsonl"))
	if strings.Count(string(raw), "\n") != 0 {
		t.Fatalf("direct calls are not logged by the loop: %s", raw)
	}
}

func TestEngineGapEndsTheBuild(t *testing.T) {
	kind := "map_marker"
	f := newFixture(t, []ScriptStep{{Calls: []ScriptCall{{"report_engine_gap", GapArgs{Need: "localize on the opened full map", Tried: "neither HUD coordinates nor a minimap are shown", NodeKind: &kind}}}}})
	b := f.open(DefaultCaps(), 50, "", "responses")
	status, err := b.Run(context.Background())
	if err != nil || status != StatusEngineGap || b.S.Gap.Class != "reserved_kind" {
		t.Fatalf("status %s (%v) gap %+v", status, err, b.S.Gap)
	}
}

func TestReplyWithoutToolCallStops(t *testing.T) {
	f := newFixture(t, []ScriptStep{{Text: "I am done thinking."}})
	b := f.open(DefaultCaps(), 50, "", "responses")
	if status, _ := b.Run(context.Background()); status != StatusStopped || !strings.Contains(b.S.Reason, "without a tool call") {
		t.Fatalf("status %s: %s", status, b.S.Reason)
	}
}

func TestJSONPatch(t *testing.T) {
	r := recipe.MenuChain()
	firstNext := r.Nodes[0].Next[0].Node
	out, err := jsonPatch(&r, `[{"op":"replace","path":"/game/start_screen","value":"character"},{"op":"add","path":"/avoid/-","value":"购买"},{"op":"remove","path":"/nodes/0/next/0"},{"op":"test","path":"/name","value":"menu_chain"}]`)
	if err != nil {
		t.Fatal(err)
	}
	if out.Game.StartScreen != "character" || out.Avoid[len(out.Avoid)-1] != "购买" || out.Nodes[0].Next[0].Node == firstNext {
		t.Fatalf("patched %+v", out.Game)
	}
	if _, err := jsonPatch(&r, `[{"op":"test","path":"/name","value":"other"}]`); err == nil {
		t.Fatal("failed test accepted")
	}
	if _, err := jsonPatch(&r, `[{"op":"add","path":"/bogus","value":1}]`); err == nil {
		t.Fatal("unknown field accepted")
	}
}

// pixelKey identifies a frame by its pixels, so the fake backend reads
// frames decoded from disk after a restart.
func pixelKey(img image.Image) uint64 {
	h := fnv.New64a()
	b := img.Bounds()
	buf := make([]byte, 0, 4*b.Dx())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		buf = buf[:0]
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			buf = append(buf, byte(r>>8), byte(g>>8), byte(bl>>8))
		}
		h.Write(buf)
	}
	return h.Sum64()
}

func TestCompilerIsAnAgentCompiler(t *testing.T) {
	f := newFixture(t, MenuChainScript())
	guard, err := spend.Open(f.ledger, 50)
	if err != nil {
		t.Fatal(err)
	}
	caps := DefaultCaps()
	caps.BudgetUSD = 50
	book := t.TempDir()
	os.MkdirAll(filepath.Join(book, "routes"), 0o700)
	os.WriteFile(filepath.Join(book, "routes", "patrol.json"), []byte(`{"waypoints":[]}`), 0o600)
	c := Compiler{Options: Options{Root: f.root, Backend: f.fake, Model: Endpoint{BaseURL: f.server.URL, Model: "gpt-6-astra", API: "responses"},
		Guard: guard, Caps: caps, Clarifier: f.answers, Games: f.games, Launcher: NoLauncher{}}}
	err = c.Compile(context.Background(), agent.CompileRequest{OutDir: f.dir,
		Book: agent.TaskBook{Name: "menu", Text: "Teleport.", AttachmentDir: book, Attachments: []recipe.Attachment{{ID: "patrol", Kind: recipe.KindRoute, Path: "routes/patrol.json"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "routes", "patrol.json")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(f.server.LastBody()), "register them with put_attachment") {
		t.Fatal("the attachments were not named in the task book")
	}
}

func TestPutAttachmentPinsTheFileDigest(t *testing.T) {
	_, b := started(t)
	os.MkdirAll(filepath.Join(b.S.RecipeDir, "routes"), 0o700)
	os.WriteFile(filepath.Join(b.S.RecipeDir, "routes", "r.json"), []byte(`{"waypoints":[]}`), 0o600)
	value := `{"id":"r","kind":"route","path":"routes/r.json","source":"test"}`
	c := call(t, b, "recipe_patch", PatchArgs{Ops: []PatchOp{{Op: opPutAttachment, Value: &value}}, Assumptions: []NewAssumption{}, VerifyAssumptions: []VerifyArg{}})
	if c.Refused || len(b.recipe.Attachments) != 1 || len(b.recipe.Attachments[0].SHA256) != 64 {
		t.Fatalf("put_attachment: %s", c.Result)
	}
	escape := `{"id":"x","kind":"route","path":"../x.json","source":""}`
	if c = call(t, b, "recipe_patch", PatchArgs{Ops: []PatchOp{{Op: opPutAttachment, Value: &escape}}, Assumptions: []NewAssumption{}, VerifyAssumptions: []VerifyArg{}}); !c.Refused {
		t.Fatalf("escaping path: %s", c.Result)
	}
}
