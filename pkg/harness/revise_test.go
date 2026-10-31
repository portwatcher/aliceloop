package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

const fabricatedRun = "20261031T101500Z-3f9a1c2e"

// fabricateRun writes the evidence of a run of zzz_daily, laid out as
// `aliceloop run` writes it under root/<recipe>/<id>: the start check
// accepted, Video passed, Lottery failed at Lottery.Claim, whose last
// judged frame is frames/0003-x.png.
func fabricateRun(t *testing.T, root, recipeName, id, digest string) string {
	t.Helper()
	dir := filepath.Join(root, recipeName, id)
	write := func(rel string, v any) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		var data []byte
		switch v := v.(type) {
		case string:
			data = []byte(v)
		default:
			data, _ = json.Marshal(v)
		}
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	video, lottery := filepath.Join(dir, "entries", "01-Video-1"), filepath.Join(dir, "entries", "02-Lottery-1")
	write("run.json", map[string]any{"recipe": recipeName, "recipe_dir": `D:\recipes\zzz_daily`, "recipe_digest": digest,
		"game": map[string]any{"id": "zenless_zone_zero", "launched": false}, "controller": "win32",
		"started": "2026-10-31T10:15:00+08:00", "ended": "2026-10-31T10:19:30+08:00",
		"start": map[string]any{"want": []string{"city"}, "screen": "city", "accepted": true, "polls": 1},
		"entries": []any{
			map[string]any{"index": 0, "name": "Video", "pass": 1, "outcome": "passed", "report": map[string]any{"run_id": "01-Video-1", "dir": video, "success": true}},
			map[string]any{"index": 1, "name": "Lottery", "pass": 1, "outcome": "failed", "error": "Lottery.Claim: no target box",
				"report": map[string]any{"run_id": "02-Lottery-1", "dir": lottery, "success": false, "failed_node": "Lottery.Claim", "failed_kind": "AliceRequire", "failed_text": "no target box for 领取"}},
		},
		"passed": false, "error": "Lottery failed: no target box for 领取"})
	write("events.jsonl", `{"kind":"AliceScreen","node":"Start.Check","ok":true,"detail":{"screen":"city"},"frame":"frames/0001-start.png"}`+"\n")
	for _, sub := range []string{"frames", "entries/02-Lottery-1/frames"} {
		os.MkdirAll(filepath.Join(dir, filepath.FromSlash(sub)), 0o755)
	}
	pngFile(t, filepath.Join(dir, "frames", "0001-start.png"), 64, 36)
	write("entries/01-Video-1/run.json", map[string]any{"run_id": "01-Video-1", "dir": video, "success": true})
	write("entries/01-Video-1/events.jsonl", `{"kind":"AliceScreen","node":"Video.Screen","ok":true,"frame":"frames/0001-video.png"}`+"\n")
	write("entries/02-Lottery-1/run.json", map[string]any{"run_id": "02-Lottery-1", "dir": lottery, "success": false, "failed_node": "Lottery.Claim"})
	write("entries/02-Lottery-1/events.jsonl", strings.Join([]string{
		`{"kind":"maa.node","node":"Lottery.Open","ok":true,"frame":"frames/0001-maa.png"}`,
		`{"kind":"AliceScreen","node":"Lottery.Screen","ok":true,"detail":{"screen":"lottery"},"frame":"frames/0002-screen.png"}`,
		`{"kind":"AliceRequire","node":"Lottery.Claim","ok":false,"error":"no target box for 领取","frame":"frames/0003-x.png"}`,
		`{"kind":"maa.task","node":"Lottery","ok":false}`,
	}, "\n")+"\n")
	write("entries/02-Lottery-1/task.json", `{"nodes":[{"name":"Lottery.Claim"},{"name":"Lottery.Open"}]}`)
	pngFile(t, filepath.Join(lottery, "frames", "0002-screen.png"), 64, 36)
	pngFile(t, filepath.Join(lottery, "frames", "0003-x.png"), 64, 36)
	return dir
}

func TestAttachTypesRuns(t *testing.T) {
	runs := t.TempDir()
	dir := fabricateRun(t, runs, "zzz_daily", fabricatedRun, "")
	lib := recipe.Library{}
	a, err := Attach(dir, lib)
	raw, _ := os.ReadFile(filepath.Join(dir, "run.json"))
	if err != nil || a.Kind != AttachRun || a.Name != fabricatedRun || a.Path != dir || a.Digest != recipe.Hash(raw) {
		t.Fatalf("run dir: %+v %v", a, err)
	}
	// One entry pass is refused, naming the run.
	if _, err := Attach(filepath.Join(dir, "entries", "02-Lottery-1"), lib); err == nil || !strings.Contains(err.Error(), "entry pass") || !strings.Contains(err.Error(), dir) {
		t.Fatalf("entry pass: %v", err)
	}
	// A run_entry run of a cook session is no recipe run.
	cookRun := filepath.Join(t.TempDir(), "x")
	os.MkdirAll(cookRun, 0o755)
	os.WriteFile(filepath.Join(cookRun, "run.json"), []byte(`{"entry":"Start","report":{}}`), 0o600)
	if _, err := Attach(cookRun, lib); err == nil || !strings.Contains(err.Error(), "not the record of a recipe run") {
		t.Fatalf("cook run: %v", err)
	}
	// A bare id is looked up only with a runs root.
	if got, err := FindRun(runs, fabricatedRun); err != nil || got != dir {
		t.Fatalf("find: %q %v", got, err)
	}
	if _, err := Attach(fabricatedRun, lib); err == nil {
		t.Fatal("a bare id attached without a runs root")
	}
	at := Attacher{Library: lib, RunsRoot: runs}
	if a, err := at.Attach(fabricatedRun); err != nil || a.Kind != AttachRun || a.Path != dir {
		t.Fatalf("bare id: %+v %v", a, err)
	}
	if _, err := at.Attach("20261030T000000Z-00000000"); err == nil || !strings.Contains(err.Error(), "installed recipe or run") {
		t.Fatalf("unknown id: %v", err)
	}
	for _, bad := range []string{"../" + fabricatedRun, "*", "2026*"} {
		if _, err := FindRun(runs, bad); err == nil {
			t.Fatalf("%q found", bad)
		}
	}
	// The same id under two recipes is ambiguous.
	fabricateRun(t, runs, "zzz_copy", fabricatedRun, "")
	if _, err := at.Attach(fabricatedRun); err == nil || !strings.Contains(err.Error(), "names 2 runs") {
		t.Fatalf("two matches: %v", err)
	}
	if err := checkAttachments([]Attachment{a, a}); err != nil {
		t.Fatalf("two runs refused: %v", err)
	}
}

// TestReviseFromARun derives a revision of examples/zzz_daily from a
// fabricated failed run, offline: the model is told the failure, reads
// the run's evidence by its ids, and gets its frames as live images, while
// nothing of the run counts as confirmed or passed.
func TestReviseFromARun(t *testing.T) {
	tmp := t.TempDir()
	base := zzzDaily(t)
	manifest, _ := os.ReadFile(filepath.Join(base, recipe.ManifestFile))
	runs := filepath.Join(tmp, "runs")
	runDir := fabricateRun(t, runs, "zzz_daily", fabricatedRun, recipe.Hash(manifest))
	at := Attacher{RunsRoot: runs}
	var atts []Attachment
	for _, p := range []string{base, fabricatedRun} {
		a, err := at.Attach(p)
		if err != nil {
			t.Fatal(err)
		}
		atts = append(atts, a)
	}
	server, err := StartScript([]ScriptStep{{Text: "Stopping here."}})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	dir := filepath.Join(tmp, "zzz_daily_2")
	guard, _ := spend.Open(filepath.Join(tmp, "spend.json"), 5)
	var log strings.Builder
	b, err := Open(Options{Root: filepath.Join(tmp, "cooks"), RecipeDir: dir, TaskBook: "Fix the lottery claim.", Attachments: atts,
		Backend: newFake(), Model: Endpoint{BaseURL: server.URL, Model: "gpt-6-astra", API: "responses"}, Guard: guard, Caps: DefaultCaps(),
		Games: &GameStore{Path: filepath.Join(tmp, "games.json")}, Launcher: NoLauncher{}, Out: &log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	pass := fabricatedRun + "/02-Lottery-1"
	if len(b.S.Imported) != 1 || b.S.Attachments[1].Stored != AttachRun {
		t.Fatalf("imported %+v, attachments %+v", b.S.Imported, b.S.Attachments)
	}
	r := b.S.Imported[0]
	if r.ID != fabricatedRun || r.Dir != runDir || r.RecipeMatch != "same" || len(r.Entries) != 2 || len(r.Failed) != 1 {
		t.Fatalf("imported run %+v", r)
	}
	f := r.Failed[0]
	if f.Entry != "Lottery" || f.Node != "Lottery.Claim" || f.Reason != "no target box for 领取" || f.EvidenceID != pass ||
		len(f.Frames) != 2 || f.Frames[1].Frame != "frames/0003-x.png" || f.Frames[1].Kind != "AliceRequire" {
		t.Fatalf("failed pass %+v", f)
	}

	req, err := b.request()
	if err != nil {
		t.Fatal(err)
	}
	first := req.Messages[0].Text
	if !strings.HasSuffix(req.System, reviseGuide) || !strings.Contains(req.System, deriveGuide) {
		t.Fatal("system prompt lacks the revise guide")
	}
	for _, want := range []string{"Failed: entry Lottery pass 1 at node Lottery.Claim (AliceRequire)", "no target box for 领取", pass, "frames/0003-x.png", "this very recipe.json", "counts for the done criteria"} {
		if !strings.Contains(first, want) {
			t.Fatalf("first message lacks %q:\n%s", want, first)
		}
	}
	if st := b.status(); !strings.Contains(st, "Attached run "+fabricatedRun+" (2026-10-31T10:15:00+08:00): failed at entry Lottery pass 1, node Lottery.Claim") ||
		!strings.Contains(st, "read_evidence ids "+fabricatedRun+", "+pass) {
		t.Fatalf("status %s", st)
	}

	c := call(t, b, "read_evidence", EvidenceArgs{Run: fabricatedRun, Part: "summary", Limit: 20})
	if c.Refused || !strings.Contains(c.Result, "Lottery.Claim") || !strings.Contains(c.Result, "zzz_daily") {
		t.Fatalf("summary: %s", c.Result)
	}
	node := "Lottery.Claim"
	if c := call(t, b, "read_evidence", EvidenceArgs{Run: pass, Part: "events", Node: &node, Limit: 20}); c.Refused || !strings.Contains(c.Result, `"total":1`) || !strings.Contains(c.Result, "0003-x.png") {
		t.Fatalf("events: %s", c.Result)
	}
	if c := call(t, b, "read_evidence", EvidenceArgs{Run: pass, Part: "task", Limit: 20}); c.Refused || !strings.Contains(c.Result, `"total":2`) {
		t.Fatalf("task: %s", c.Result)
	}
	frame := "frames/0003-x.png"
	c = call(t, b, "read_evidence", EvidenceArgs{Run: pass, Part: "frame", Frame: &frame, Limit: 20})
	var got struct {
		Image string `json:"image"`
	}
	if c.Refused || json.Unmarshal([]byte(c.Result), &got) != nil {
		t.Fatalf("frame: %s", c.Result)
	}
	if info, ok := b.images.info(got.Image); !ok || !info.Live || info.Source != "run:"+pass+"/frames/0003-x.png" {
		t.Fatalf("frame image %+v", info)
	}
	start := "frames/0001-start.png"
	if c := call(t, b, "read_evidence", EvidenceArgs{Run: fabricatedRun, Part: "frame", Frame: &start, Limit: 20}); c.Refused {
		t.Fatalf("start frame: %s", c.Result)
	}
	for _, bad := range []string{"..", fabricatedRun + "/..", fabricatedRun + "/../../x", fabricatedRun + "/02-Lottery-1/..", runDir, "/" + fabricatedRun,
		fabricatedRun + `\entries`, "20261030T000000Z-00000000", fabricatedRun + "/03-Rewards-1", "zzz_daily/" + fabricatedRun} {
		if c := call(t, b, "read_evidence", EvidenceArgs{Run: bad, Part: "summary", Limit: 20}); !c.Refused {
			t.Fatalf("%q read: %s", bad, c.Result)
		}
	}
	escape := "../run.json"
	if c := call(t, b, "read_evidence", EvidenceArgs{Run: pass, Part: "frame", Frame: &escape, Limit: 20}); !c.Refused {
		t.Fatalf("a frame outside the pass: %s", c.Result)
	}
	if len(b.S.Confirmations) != 0 || len(b.S.Passes) != 0 || len(b.S.Runs) != 0 {
		t.Fatalf("the run counted: confirmations %v, passes %v, runs %v", b.S.Confirmations, b.S.Passes, b.S.Runs)
	}

	status, err := b.Run(context.Background())
	b.Close()
	if err != nil || status != StatusStopped {
		t.Fatalf("status %s: %v\n%s", status, err, log.String())
	}
	var rec CookRecord
	raw, _ := os.ReadFile(filepath.Join(dir, RecordFile))
	if err := json.Unmarshal(raw, &rec); err != nil || len(rec.Imported) != 1 || rec.Imported[0].ID != fabricatedRun || rec.From == nil {
		t.Fatalf("cook.json %s: %v", raw, err)
	}
	loaded, err := LoadSession(b.Dir)
	if err != nil || len(loaded.Imported) != 1 || len(loaded.Imported[0].Failed[0].Frames) != 2 {
		t.Fatalf("session.json: %v", err)
	}
}

// A run of another version of the recipe, continued in place, is flagged.
func TestImportedRunOfAnotherVersion(t *testing.T) {
	runs := t.TempDir()
	dir := fabricateRun(t, runs, "zzz_daily", fabricatedRun, "0123")
	a, err := Attach(dir, recipe.Library{})
	if err != nil {
		t.Fatal(err)
	}
	list, err := importRuns([]Attachment{a})
	if err != nil {
		t.Fatal(err)
	}
	matchRecipe(list, nil, zzzDaily(t))
	if list[0].RecipeMatch != "other" {
		t.Fatalf("match %q", list[0].RecipeMatch)
	}
	if out := list[0].Outcome(); out != "failed at entry Lottery pass 1, node Lottery.Claim (AliceRequire): no target box for 领取" {
		t.Fatalf("outcome %q", out)
	}
}
