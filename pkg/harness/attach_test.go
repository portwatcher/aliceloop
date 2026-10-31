package harness

import (
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

// pngFile writes a w×h PNG.
func pngFile(t *testing.T, path string, w, h int) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
}

func zzzDaily(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "examples", "zzz_daily"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestAttachTypesFilesByWhatTheyAre(t *testing.T) {
	tmp := t.TempDir()
	base := zzzDaily(t)
	zip := filepath.Join(tmp, "zzz.zip")
	zf, err := os.Create(zip)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := recipe.Pack(base, zf); err != nil {
		t.Fatal(err)
	}
	zf.Close()
	lib := recipe.Library{Root: filepath.Join(tmp, "lib")}
	if _, err := lib.Install(zip, false); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"notes.md": "# Team\nEllen, Lycaon, Soukaku", "route.json": `{"points":[]}`, "Game.exe": "MZ", "data.yaml": "a: 1\n"}
	for name, body := range files {
		os.WriteFile(filepath.Join(tmp, name), []byte(body), 0o600)
	}
	pngFile(t, filepath.Join(tmp, "shot.png"), 32, 18)
	os.WriteFile(filepath.Join(tmp, "fake.png"), []byte("not an image"), 0o600)
	os.MkdirAll(filepath.Join(tmp, "plain"), 0o755)

	for path, want := range map[string]string{
		base: AttachRecipe, zip: AttachRecipe, "zzz_daily": AttachRecipe,
		filepath.Join(tmp, "notes.md"): AttachText, filepath.Join(tmp, "shot.png"): AttachImage,
		filepath.Join(tmp, "Game.exe"): AttachExecutable, filepath.Join(tmp, "route.json"): AttachFile,
		filepath.Join(tmp, "data.yaml"): AttachFile, filepath.Join(tmp, "fake.png"): AttachFile,
	} {
		a, err := Attach(path, lib)
		if err != nil || a.Kind != want {
			t.Fatalf("%s: %+v, %v; want %s", path, a, err, want)
		}
		if want == AttachRecipe && (a.Name != "zzz_daily" || len(a.Digest) != 64) {
			t.Fatalf("%s: recipe attachment %+v", path, a)
		}
	}
	for _, bad := range []string{filepath.Join(tmp, "plain"), filepath.Join(tmp, "missing.txt"), "no_such_recipe"} {
		if _, err := Attach(bad, lib); err == nil {
			t.Fatalf("%s attached", bad)
		}
	}
	two := []Attachment{{Path: "a", Kind: AttachRecipe}, {Path: "b", Kind: AttachRecipe}}
	if err := checkAttachments(two); err == nil {
		t.Fatal("two base recipes accepted")
	}
}

func TestCheckRecipeDir(t *testing.T) {
	tmp := t.TempDir()
	if st, err := CheckRecipeDir(filepath.Join(tmp, "new"), false); err != nil || st != DirNew {
		t.Fatalf("missing: %s %v", st, err)
	}
	stopped := filepath.Join(tmp, "stopped")
	os.MkdirAll(filepath.Join(stopped, attachmentsDir), 0o755)
	os.WriteFile(filepath.Join(stopped, RecordFile), []byte("{}"), 0o600)
	if st, err := CheckRecipeDir(stopped, true); err != nil || st != DirNew {
		t.Fatalf("a stopped cook's leftovers: %s %v", st, err)
	}
	if st, err := CheckRecipeDir(zzzDaily(t), false); err != nil || st != DirContinue {
		t.Fatalf("recipe: %s %v", st, err)
	}
	if _, err := CheckRecipeDir(zzzDaily(t), true); err == nil {
		t.Fatal("derived into a recipe directory")
	}
	other := filepath.Join(tmp, "other")
	os.MkdirAll(other, 0o755)
	os.WriteFile(filepath.Join(other, "notes.txt"), nil, 0o600)
	if _, err := CheckRecipeDir(other, false); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatalf("non-empty: %v", err)
	}
}

// TestDeriveWithAttachments derives zzz_liyue from examples/zzz_daily with
// a text, a reference image, a route and the executable attached, offline:
// the copy is renamed and loads, the model is told it derives and sees the
// image, ask_exe_dir answers from the attachment, and cook.json records it.
func TestDeriveWithAttachments(t *testing.T) {
	tmp := t.TempDir()
	notes, shot, route, exe := filepath.Join(tmp, "team.md"), filepath.Join(tmp, "liyue.png"), filepath.Join(tmp, "route.json"), filepath.Join(tmp, "ZenlessZoneZero.exe")
	os.WriteFile(notes, []byte("Ellen, Lycaon, Soukaku; rotation EQ"), 0o600)
	os.WriteFile(route, []byte(`{"points":[[1,2]]}`), 0o600)
	os.WriteFile(exe, []byte("MZ"), 0o600)
	pngFile(t, shot, 64, 36)
	var atts []Attachment
	for _, p := range []string{zzzDaily(t), notes, shot, route, exe} {
		a, err := Attach(p, recipe.Library{})
		if err != nil {
			t.Fatal(err)
		}
		atts = append(atts, a)
	}
	steps := []ScriptStep{
		{Calls: []ScriptCall{{"ask_exe_dir", AskExeArgs{Question: "Where is the game?"}}, {"recipe_get", RecipeGetArgs{Part: "summary"}}}},
		{Text: "Stopping here."},
	}
	server, err := StartScript(steps)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	dir := filepath.Join(tmp, "zzz_liyue")
	guard, _ := spend.Open(filepath.Join(tmp, "spend.json"), 5)
	games := &GameStore{Path: filepath.Join(tmp, "games.json")}
	var log strings.Builder
	b, err := Open(Options{Root: filepath.Join(tmp, "cooks"), RecipeDir: dir, TaskBook: "Everything the same; spend the stamina in Liyue.", Attachments: atts,
		Backend: newFake(), Model: Endpoint{BaseURL: server.URL, Model: "gpt-6-astra", API: "responses"}, Guard: guard, Caps: DefaultCaps(),
		Games: games, Launcher: NoLauncher{}, Out: &log})
	if err != nil {
		t.Fatal(err)
	}
	l, err := recipe.Load(dir)
	if err != nil || l.Name != "zzz_liyue" {
		t.Fatalf("derived recipe: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pipeline", "zzz_daily.json")); !os.IsNotExist(err) {
		t.Fatalf("the base's pipeline file stayed: %v", err)
	}
	if b.S.From == nil || b.S.From.Name != "zzz_daily" || b.S.From.Digest != atts[0].Digest || len(b.S.From.Entries) == 0 {
		t.Fatalf("from %+v", b.S.From)
	}
	if !strings.Contains(b.S.TaskBook, "# Attached team.md") || !strings.Contains(b.S.TaskBook, "rotation EQ") {
		t.Fatalf("task %q", b.S.TaskBook)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "attachments", "route.json")); string(got) != `{"points":[[1,2]]}` {
		t.Fatalf("route copy %q", got)
	}
	img := b.S.Attachments[2]
	info, ok := b.images.info(img.Stored)
	if !ok || info.Live || info.Source != "attach:liyue.png" {
		t.Fatalf("reference image %+v %+v", img, info)
	}
	req, err := b.request()
	if err != nil {
		t.Fatal(err)
	}
	first := req.Messages[0]
	if !strings.HasSuffix(req.System, deriveGuide) || !strings.Contains(first.Text, "Derive this recipe from zzz_daily") ||
		!strings.Contains(first.Text, "attachments/route.json") || len(first.Images) != 1 {
		t.Fatalf("first request: %q, %d images", first.Text, len(first.Images))
	}
	if st := b.status(); !strings.Contains(st, "Derived from recipe zzz_daily") || !strings.Contains(st, img.Stored) {
		t.Fatalf("status %s", st)
	}
	status, err := b.Run(context.Background())
	b.Close()
	if err != nil || status != StatusStopped {
		t.Fatalf("status %s: %v\n%s", status, err, log.String())
	}
	if got, _ := games.Get("zenless_zone_zero"); got != exe {
		t.Fatalf("ask_exe_dir stored %q\n%s", got, log.String())
	}
	var rec CookRecord
	raw, _ := os.ReadFile(filepath.Join(dir, RecordFile))
	if err := json.Unmarshal(raw, &rec); err != nil || rec.From == nil || rec.From.Name != "zzz_daily" || len(rec.Attachments) != 5 {
		t.Fatalf("cook.json %s: %v", raw, err)
	}
}

// A session of `aliceloop build` (version aliceloop.build/1 under the old
// builds root) is found and loaded by --resume.
func TestResumeFindsLegacySessions(t *testing.T) {
	tmp := t.TempDir()
	cooks, builds := filepath.Join(tmp, "cooks"), filepath.Join(tmp, "builds")
	dir := filepath.Join(tmp, "daily")
	s := newSession("20261028T104500Z-3f9a1c2e", "daily", dir, "old task")
	s.Version = LegacySessionVersion
	old := filepath.Join(builds, "daily", s.ID)
	os.MkdirAll(old, 0o700)
	if err := s.save(old); err != nil {
		t.Fatal(err)
	}
	got, err := ResumeDir([]string{cooks, builds}, dir, "")
	if err != nil || got != old {
		t.Fatalf("resume dir %q: %v", got, err)
	}
	if got, err := ResumeDir([]string{cooks, builds}, dir, s.ID); err != nil || got != old {
		t.Fatalf("named session %q: %v", got, err)
	}
	if loaded, err := LoadSession(got); err != nil || loaded.TaskBook != "old task" {
		t.Fatalf("load: %v", err)
	}
	if _, err := ResumeDir([]string{cooks}, dir, ""); err == nil || !strings.Contains(err.Error(), "no cook session") {
		t.Fatalf("no session: %v", err)
	}
}

// An attached map image is a reference image and also a file in the
// recipe directory, which put_attachment registers as a world_map that
// recipe.Load accepts; it never measures anything or becomes a template.
func TestAttachedMapBecomesAWorldMap(t *testing.T) {
	src := filepath.Join(t.TempDir(), "aion_map.png")
	pngFile(t, src, 400, 300)
	a, err := Attach(src, recipe.Library{})
	if err != nil || a.Kind != AttachImage {
		t.Fatalf("attach: %+v %v", a, err)
	}
	_, b := startedWith(t, []Attachment{a})
	att := b.S.Attachments[0]
	if att.File != "attachments/aion_map.png" || !strings.HasPrefix(att.Stored, "img-") {
		t.Fatalf("stored %+v", att)
	}
	data, err := os.ReadFile(filepath.Join(b.S.RecipeDir, "attachments", "aion_map.png"))
	if err != nil || recipe.Hash(data) != a.Digest {
		t.Fatalf("copy: %v", err)
	}
	if info, _ := b.images.info(att.Stored); info.Live {
		t.Fatal("an attached image counts as live")
	}
	if text := b.attachmentsText(); !strings.Contains(text, "attachments/aion_map.png") || !strings.Contains(text, "world_map") {
		t.Fatalf("task text %q", text)
	}
	put := func(value string) Call {
		return call(t, b, "recipe_patch", PatchArgs{Ops: []PatchOp{{Op: opPutAttachment, Value: &value}}, Assumptions: []NewAssumption{}, VerifyAssumptions: []VerifyArg{}})
	}
	if c := put(`{"id":"aion_world","kind":"world_map","path":"attachments/aion_map.png","source":"attached by the owner"}`); c.Refused || c.Failed {
		t.Fatalf("put world_map: %s", c.Result)
	}
	l, err := recipe.Load(b.S.RecipeDir)
	if err != nil {
		t.Fatal(err)
	}
	if m, err := l.WorldMap("aion_world"); err != nil || m.Bounds().Dx() != 400 {
		t.Fatalf("world map: %v", err)
	}
	// Not an image: refused as a world_map; a map under image/ is refused.
	os.WriteFile(filepath.Join(b.S.RecipeDir, "attachments", "notes.json"), []byte("{}"), 0o644)
	if c := put(`{"id":"bad","kind":"world_map","path":"attachments/notes.json","source":""}`); !c.Refused || !strings.Contains(c.Result, "PNG or JPEG") {
		t.Fatalf("a JSON world map: %s", c.Result)
	}
	os.MkdirAll(filepath.Join(b.S.RecipeDir, "image"), 0o755)
	os.WriteFile(filepath.Join(b.S.RecipeDir, "image", "map.png"), data, 0o644)
	if c := put(`{"id":"map2","kind":"world_map","path":"image/map.png","source":""}`); !c.Refused || !strings.Contains(c.Result, "under image/") {
		t.Fatalf("a world map under image/: %s", c.Result)
	}
	// The map is no template: template_match refuses it, and its path is
	// not a template the measurement rule could count.
	if c := call(t, b, "template_match", TemplateArgs{Image: att.Stored, Template: "attachments/aion_map.png", Threshold: .8, Method: 5}); !c.Refused {
		t.Fatalf("the map as a template: %s", c.Result)
	}
	if d := templateDigests(b.recipe); len(d) != 0 {
		t.Fatalf("template digests %v", d)
	}
}
