package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// noBackend is a backend without a window: the scripted builds here never
// observe the game.
type noBackend struct{}

func (noBackend) Connect(context.Context, string) (harness.Window, error) {
	return harness.Window{}, harness.ErrNotConnected
}
func (noBackend) Capture(context.Context) (image.Image, error)          { return nil, harness.ErrNotConnected }
func (noBackend) Click(context.Context, int, int) error                 { return harness.ErrNotConnected }
func (noBackend) Key(context.Context, string) error                     { return harness.ErrNotConnected }
func (noBackend) Scroll(context.Context, int, int, int) error           { return harness.ErrNotConnected }
func (noBackend) KeyHold(context.Context, string, int) error            { return harness.ErrNotConnected }
func (noBackend) Drag(context.Context, int, int, int, int, int) error   { return harness.ErrNotConnected }
func (noBackend) Reload(context.Context, string) error                  { return nil }
func (noBackend) Classify(context.Context, image.Image) (string, error) { return "unknown", nil }
func (noBackend) Close() error                                          { return nil }
func (noBackend) MatchFeatures(context.Context, image.Image, image.Image, string, int) ([]nav.FeatureHit, error) {
	return nil, harness.ErrNotConnected
}
func (noBackend) Recognize(context.Context, image.Image, recipe.Recognition) (harness.Recognized, error) {
	return harness.Recognized{}, nil
}
func (noBackend) TestNodes(context.Context, image.Image, []string) ([]harness.NodeResult, error) {
	return nil, nil
}
func (noBackend) RunEntry(context.Context, string, bool, *evidence.Run) (harness.EntryRun, error) {
	return harness.EntryRun{}, harness.ErrNotConnected
}

func text(v any) *string {
	b, _ := json.Marshal(v)
	s := string(b)
	return &s
}

func str(s string) *string { return &s }

// questionScript writes a game block, asks for the executable, asks the
// user a question, then asks again and waits there for Stop.
func questionScript() []harness.ScriptStep {
	game := recipe.Game{ID: "testgame", Title: "Test game", WindowTitle: "sim", Language: "zh-CN", Platform: recipe.PlatformWindows}
	ask := func(id string) harness.ScriptCall {
		option := func(label string) map[string]any { return map[string]any{"label": label, "description": nil} }
		return harness.ScriptCall{Name: "ask_user", Args: map[string]any{"reason": "the task book leaves it open", "questions": []map[string]any{{
			"id": id, "header": nil, "question": "Which daily first?", "options": []any{option("mail"), option("shop")}, "multi_select": false, "kind": nil}}}}
	}
	return []harness.ScriptStep{
		{Text: "Writing the game block.", Calls: []harness.ScriptCall{{Name: "recipe_patch", Args: harness.PatchArgs{Ops: []harness.PatchOp{
			{Op: "set", Name: str("game"), Value: text(game)},
			{Op: "put_node", Value: text(recipe.Node{Name: "Start", Recognition: recipe.Recognition{Type: recipe.DirectHit}, Action: recipe.Action{Type: recipe.DoNothing}})},
			{Op: "set", Name: str("entry"), Value: text("Start")},
		}, Assumptions: []harness.NewAssumption{{Assumption: "the game starts on its menu", Reason: "not seen yet", Verify: "screenshot"}}, VerifyAssumptions: []harness.VerifyArg{}}}}},
		{Calls: []harness.ScriptCall{{Name: "ask_exe_dir", Args: harness.AskExeArgs{Question: "Where is the game's executable?"}}}},
		{Calls: []harness.ScriptCall{ask("first")}},
		{Calls: []harness.ScriptCall{{Name: "show_image", Args: harness.ShowArgs{Image: "img-0001"}}, ask("again")}},
	}
}

func scriptedSetup(t *testing.T, c *console, steps []harness.ScriptStep) {
	server, err := harness.StartScript(steps)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	c.s.CookSetup = func(_ context.Context, req CookRequest) (harness.Options, func(), error) {
		return harness.Options{Root: c.s.cooksRoot(), RecipeDir: req.RecipeDir, TaskBook: req.TaskBook, Caps: req.Caps, Backend: noBackend{},
			Model: harness.Endpoint{BaseURL: server.URL, Model: "gpt-6-astra", API: "responses"}, OpenGuard: harness.SessionLedger(req.Caps.BudgetUSD),
			Games: &harness.GameStore{Path: c.s.games().Path}, Launcher: harness.NoLauncher{}}, nil, nil
	}
}

func pngBytes(t *testing.T, w, h int) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBuildChatQuestionsUploadAndStop(t *testing.T) {
	c := newConsole(t)
	scriptedSetup(t, c, questionScript())
	var e map[string]any
	for _, body := range []map[string]any{
		{"name": "../x", "task": "t"},
		{"name": "daily"},
		{"dir": "relative/dir", "task": "t"},
		{"name": "daily", "task": "t", "caps": map[string]any{"budget_usd": 5000}},
		{"name": "daily", "task": "t", "game": filepath.Join(t.TempDir(), "missing.exe")},
	} {
		if code := c.do("POST", "/api/cooks", body, &e); code != 400 {
			t.Fatalf("%v accepted: %d %v", body, code, e)
		}
	}
	var st buildStatus
	if code := c.do("POST", "/api/cooks", map[string]any{"name": "daily", "task": "Collect the mail.", "caps": map[string]any{"budget_usd": 2, "max_tool_calls": 20, "max_inputs": 0, "timeout_minutes": 5}}, &st); code != 200 {
		t.Fatalf("start: %d %v", code, st)
	}
	if st.RecipeDir != filepath.Join(c.home, "drafts", "daily") || st.Caps.BudgetUSD != 2 || st.Caps.MaxToolCalls != 20 || st.Model != "gpt-6-astra" {
		t.Fatalf("status %+v", st)
	}
	if code := c.do("POST", "/api/cooks", map[string]any{"name": "other", "task": "t"}, &e); code != 409 || e["cook"] != st.ID {
		t.Fatalf("a second build: %d %v", code, e)
	}
	installZZZ(c)
	if code := c.do("POST", "/api/runs", map[string]any{"recipe": "zzz_daily", "game": writeExe(t, "Z.exe")}, &e); code != 409 {
		t.Fatalf("a run during a live build: %d %v", code, e)
	}
	base := "/api/cooks/" + st.ID
	pending := func(kind string) *clarify.Request {
		var q *clarify.Request
		waitFor(t, func() bool {
			var cur buildStatus
			c.do("GET", base, nil, &cur)
			q = cur.Question
			if cur.Ended != nil {
				s, _ := harness.LoadSession(cur.SessionDir)
				for _, r := range s.Rounds {
					for _, call := range r.Calls {
						t.Logf("%s: %s", call.Name, call.Summary)
					}
				}
				t.Fatalf("the build ended: %+v", cur)
			}
			return q != nil && (kind == "" || q.Questions[0].Kind == kind) && (kind != "" || q.Questions[0].Kind == "")
		})
		return q
	}
	q := pending(clarify.KindPath)
	answer := func(round int, a clarify.Answer) int {
		return c.do("POST", base+"/answer", map[string]any{"round": round, "answers": []clarify.Answer{a}}, &e)
	}
	if code := answer(q.Round, clarify.Answer{ID: "exe", Text: filepath.Join(t.TempDir(), "missing.exe")}); code != 400 {
		t.Fatalf("a missing executable was accepted: %d", code)
	}
	exe := writeExe(t, "Game.exe")
	if code := answer(q.Round, clarify.Answer{ID: "exe", Text: exe}); code != 200 {
		t.Fatalf("answer exe: %d %v", code, e)
	}
	// The cook stores the answer after the broker hands it over.
	waitFor(t, func() bool { got, _ := c.s.games().Remembered("testgame"); return got == exe })
	q = pending("")
	if code := c.do("POST", base+"/upload?name=menu.png", pngBytes(t, 32, 18), &e); code != 200 || e["queued"] != true {
		t.Fatalf("upload: %d %v", code, e)
	}
	if code := c.do("POST", base+"/upload", []byte("not an image"), &e); code != 400 {
		t.Fatalf("a non-image upload: %d", code)
	}
	if code := answer(q.Round+1, clarify.Answer{ID: "first", Selected: []string{"mail"}}); code != 409 {
		t.Fatalf("a stale round was accepted: %d", code)
	}
	if code := answer(q.Round, clarify.Answer{ID: "first", Selected: []string{"mail"}}); code != 200 {
		t.Fatalf("answer: %d %v", code, e)
	}
	pending("")
	var preview struct {
		Recipe      *recipe.Recipe       `json:"recipe"`
		Report      harness.Report       `json:"report"`
		Images      []harness.ImageInfo  `json:"images"`
		Assumptions []harness.Assumption `json:"assumptions"`
	}
	if code := c.do("GET", base+"/recipe", nil, &preview); code != 200 || preview.Recipe == nil || preview.Recipe.Game.ID != "testgame" ||
		preview.Report.Verified || len(preview.Images) != 1 || preview.Images[0].Source != "upload:menu" || len(preview.Assumptions) != 1 {
		t.Fatalf("preview: %d %+v", code, preview)
	}
	var raw []byte
	if code := c.do("GET", base+"/images/img-0001.png", nil, &raw); code != 200 || !bytes.HasPrefix(raw, []byte("\x89PNG")) {
		t.Fatalf("image: %d", code)
	}
	if code := c.do("GET", base+"/images/..%2Fsession.json", nil, &raw); code != 400 && code != 404 {
		t.Fatalf("image path escape: %d", code)
	}
	if code := c.do("GET", base+"/recipe.json", nil, &raw); code != 200 || !strings.Contains(string(raw), `"testgame"`) {
		t.Fatalf("recipe.json: %d", code)
	}
	if code := c.do("POST", base+"/stop", nil, &st); code != 200 {
		t.Fatalf("stop: %d", code)
	}
	events := c.stream(base+"/events", 10*time.Second)
	var types []string
	rounds, calls := map[int]bool{}, 0
	for _, ev := range events {
		types = append(types, ev.Type)
		var d map[string]any
		json.Unmarshal(ev.Data, &d)
		switch ev.Type {
		case "round":
			for _, call := range d["calls"].([]any) {
				rounds[int(call.(map[string]any)["seq"].(float64))] = true
			}
		case "call":
			calls++
			seq := int(d["seq"].(float64))
			if !rounds[seq] || d["meter"] == nil || d["summary"] == "" {
				t.Fatalf("call %d before its round or without a meter: %v", seq, d)
			}
		}
	}
	joined := strings.Join(types, " ")
	for _, want := range []string{"question", "answered", "upload", "image", "log"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("no %s event: %s", want, joined)
		}
	}
	if calls < 4 {
		t.Fatalf("%d calls: %s", calls, joined)
	}
	st = buildStatus{}
	c.do("GET", base, nil, &st)
	if st.State != harness.StatusStopped || st.Ended == nil || st.Question != nil || st.Counters.SpentUSD <= 0 {
		t.Fatalf("final status %+v", st)
	}
	if code := c.do("POST", base+"/upload", pngBytes(t, 4, 4), &e); code != 409 {
		t.Fatalf("upload after the end: %d", code)
	}
	// The draft loads: it downloads as a zip and installs once.
	if code := c.do("GET", base+"/export", nil, &raw); code != 200 || !bytes.HasPrefix(raw, []byte("PK")) {
		t.Fatalf("export: %d", code)
	}
	var in recipeView
	if code := c.do("POST", base+"/install", nil, &in); code != 200 || in.Name != "daily" || in.Game.ID != "testgame" {
		t.Fatalf("install: %d %+v", code, in)
	}
	if code := c.do("POST", base+"/install", nil, &e); code != 409 {
		t.Fatalf("a second install without force: %d", code)
	}
}

// A real build without an API key is refused before a session opens.
func TestBuildNeedsAnAPIKey(t *testing.T) {
	c := newConsole(t)
	var e map[string]any
	if code := c.do("POST", "/api/cooks", map[string]any{"name": "daily", "task": "t"}, &e); code != 400 || !strings.Contains(e["error"].(string), "no API key") {
		t.Fatalf("no key: %d %v", code, e)
	}
	if code := c.do("GET", "/api/cooks/nope/recipe", nil, &e); code != 404 {
		t.Fatalf("unknown build: %d", code)
	}
}

// The Cook page's request follows the terminal's rules: a directory with
// other files and no recipe.json is refused, attachments are typed, and a
// base recipe is derived only into a new directory.
func TestCookRequestDirectoryAndAttachments(t *testing.T) {
	c := newConsole(t)
	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "notes.txt"), nil, 0o600)
	base, _ := filepath.Abs(filepath.Join("..", "..", "examples", "zzz_daily"))
	for _, tc := range []struct {
		body map[string]any
		want string
	}{
		{map[string]any{"dir": other, "task": "t"}, "not empty"},
		{map[string]any{"name": "daily", "task": "t", "attachments": []string{filepath.Join(other, "missing.md")}}, "no such file"},
		{map[string]any{"dir": base, "task": "t", "attachments": []string{base}}, "already holds a recipe"},
		{map[string]any{"name": "liyue", "task": "t", "attachments": []string{base}}, "no API key"},
	} {
		var e map[string]any
		if code := c.do("POST", "/api/cooks", tc.body, &e); code != 400 || !strings.Contains(e["error"].(string), tc.want) {
			t.Fatalf("%v: %d %v", tc.body, code, e)
		}
	}
}
