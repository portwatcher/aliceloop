package webui

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type upload struct {
	Stage string `json:"stage"`
	Item  string `json:"item"`
	Error string `json:"error"`
}

type typedList struct {
	Attachments []stagedView `json:"attachments"`
	Error       string       `json:"error"`
}

// put uploads one file of an item and returns the ids.
func (c *console) put(stage, item, path string, data []byte) (upload, int) {
	c.t.Helper()
	q := url.Values{"stage": {stage}, "item": {item}, "path": {path}}
	var u upload
	code := c.do("POST", "/api/cooks/uploads?"+q.Encode(), data, &u)
	return u, code
}

// putItem uploads files (path → content) as one item and types it.
func (c *console) putItem(stage string, files map[string][]byte) (string, typedList) {
	c.t.Helper()
	item := ""
	for p, data := range files {
		u, code := c.put(stage, item, p, data)
		if code != 200 {
			c.t.Fatalf("upload %s: %d %s", p, code, u.Error)
		}
		stage, item = u.Stage, u.Item
	}
	var out typedList
	if code := c.do("POST", "/api/cooks/uploads/"+stage+"/"+item, nil, &out); code != 200 {
		c.t.Fatalf("finish %s/%s: %d %s", stage, item, code, out.Error)
	}
	return stage, out
}

func exampleDir(t *testing.T) string {
	dir, err := filepath.Abs(filepath.Join("..", "..", "examples", "zzz_daily"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// recipeFolder is the example recipe's files under folder/.
func recipeFolder(t *testing.T, folder string) map[string][]byte {
	l, err := recipe.Load(exampleDir(t))
	if err != nil {
		t.Fatal(err)
	}
	files, err := recipe.Files(l)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(l.Dir, filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		out[folder+"/"+f] = data
	}
	return out
}

// Dropped files are typed by content as the terminal types pasted ones: a
// task text, a reference image, a file for the recipe, a packed recipe
// and a recipe folder are bases, any other folder is one attachment per
// file; a .exe is not uploaded.
func TestUploadsAreTypedLikeTheTerminal(t *testing.T) {
	c := newConsole(t)
	stage, txt := c.putItem("", map[string][]byte{"notes.md": []byte("# Daily\nclaim the mail")})
	if len(txt.Attachments) != 1 || txt.Attachments[0].Kind != harness.AttachText || !strings.HasPrefix(txt.Attachments[0].Ref, stage+"/") {
		t.Fatalf("text %+v", txt)
	}
	for _, tc := range []struct {
		files map[string][]byte
		kinds []string
	}{
		{map[string][]byte{"screenshot-1.png": pngBytes(t, 8, 6)}, []string{harness.AttachImage}},
		{map[string][]byte{"liyue.json": []byte(`{"route":[]}`)}, []string{harness.AttachFile}},
		{map[string][]byte{"zzz_daily.zip": packed(t, exampleDir(t))}, []string{harness.AttachRecipe}},
		{recipeFolder(t, "zzz_daily"), []string{harness.AttachRecipe}},
		{map[string][]byte{"routes/a.json": []byte("{}"), "routes/sub/b.txt": []byte("go left")}, []string{harness.AttachFile, harness.AttachText}},
	} {
		_, out := c.putItem(stage, tc.files)
		if len(out.Attachments) != len(tc.kinds) {
			t.Fatalf("%d files: %+v", len(tc.files), out)
		}
		for i, a := range out.Attachments {
			if a.Kind != tc.kinds[i] {
				t.Fatalf("kind %d: %+v", i, out.Attachments)
			}
			if a.Kind == harness.AttachRecipe && (a.Base == nil || a.Base.Name != "zzz_daily" || len(a.Base.Entries) == 0 || len(a.Base.Screens) == 0) {
				t.Fatalf("base %+v", a.Base)
			}
		}
	}
	// A zip that is not a recipe is refused and its upload removed.
	u, _ := c.put(stage, "", "notes.zip", zipOf(t, "a.txt", "x"))
	var e map[string]any
	if code := c.do("POST", "/api/cooks/uploads/"+u.Stage+"/"+u.Item, nil, &e); code != 400 || !strings.Contains(e["error"].(string), "packed recipe") {
		t.Fatalf("bad zip: %d %v", code, e)
	}
	if _, err := os.Stat(filepath.Join(c.s.stagingRoot(), u.Stage, u.Item)); !os.IsNotExist(err) {
		t.Fatalf("refused upload kept: %v", err)
	}
}

// Upload names follow the install rules, a file is uploaded once, and the
// file and stage caps hold.
func TestUploadsRefuseUnsafeNamesAndSizes(t *testing.T) {
	c := newConsole(t)
	for _, name := range []string{"", "../x.md", "a/../../x.md", "/abs.md", `a\b.md`, "C:x.md", "con.txt", "a/./b.md", "trail.", "a//b.md", "Game.exe", "dir/game.EXE"} {
		if u, code := c.put("", "", name, []byte("x")); code != 400 {
			t.Fatalf("%q accepted: %d %+v", name, code, u)
		}
	}
	u, code := c.put("", "", "dir/a.md", []byte("x"))
	if code != 200 {
		t.Fatalf("upload: %d %+v", code, u)
	}
	if again, code := c.put(u.Stage, u.Item, "dir/a.md", []byte("y")); code != 400 || !strings.Contains(again.Error, "twice") {
		t.Fatalf("twice: %d %+v", code, again)
	}
	// The stage cap counts what is staged already.
	c.s.stages[u.Stage] = stageUsage{bytes: maxStagedBytes - 4, files: 1}
	if over, code := c.put(u.Stage, u.Item, "dir/b.md", []byte("12345")); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("over the stage cap: %d %+v", code, over)
	}
	// A file over the per-file cap is refused by its Content-Length.
	req := httptest.NewRequest("POST", "/api/cooks/uploads?path=big.bin", bytes.NewReader([]byte("x")))
	req.Host, req.ContentLength = "127.0.0.1", maxStagedFile+1
	rec := httptest.NewRecorder()
	c.s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("over the file cap: %d %s", rec.Code, rec.Body)
	}
	// A link inside the staging area is not followed.
	outside := t.TempDir()
	link := filepath.Join(c.s.stagingRoot(), u.Stage, u.Item, "link")
	if err := os.Symlink(outside, link); err != nil && runtime.GOOS == "windows" {
		// A junction needs no privilege.
		err = exec.Command("cmd", "/c", "mklink", "/J", link, outside).Run()
	}
	if _, err := os.Lstat(link); err != nil {
		t.Logf("no link here (%v); skipping the link case", err)
	} else if l, code := c.put(u.Stage, u.Item, "link/x.md", []byte("x")); code != 400 || !strings.Contains(l.Error, "link") {
		t.Fatalf("through a link: %d %+v", code, l)
	}
	// Removing an item deletes its files.
	var e map[string]any
	if code := c.do("DELETE", "/api/cooks/uploads/"+u.Stage+"/"+u.Item, nil, &e); code != 200 {
		t.Fatalf("remove: %d %v", code, e)
	}
	if _, err := os.Stat(filepath.Join(c.s.stagingRoot(), u.Stage, u.Item)); !os.IsNotExist(err) {
		t.Fatalf("removed item still there: %v", err)
	}
}

// captureCook makes CookSetup record the request and refuse it, so the
// start request's typing is visible without a cook.
func captureCook(c *console) *CookRequest {
	var got CookRequest
	c.s.CookSetup = func(_ context.Context, req CookRequest) (harness.Options, func(), error) {
		got = req
		return harness.Options{}, nil, failf(http.StatusTeapot, "captured")
	}
	return &got
}

// The start request carries staged files, pasted paths, installed names
// and example:<name>, all typed by harness.Attach.
func TestStartCarriesStagedFilesAndDerivesByName(t *testing.T) {
	c := newConsole(t)
	got := captureCook(c)
	stage, img := c.putItem("", map[string][]byte{"ref.png": pngBytes(t, 4, 4)})
	_, folder := c.putItem(stage, map[string][]byte{"routes/a.json": []byte("{}"), "routes/b.md": []byte("go left")})
	md := filepath.Join(t.TempDir(), "task.md")
	os.WriteFile(md, []byte("claim the mail"), 0o644)
	staged := []string{img.Attachments[0].Ref, folder.Attachments[0].Ref, folder.Attachments[1].Ref}
	var e map[string]any
	if code := c.do("POST", "/api/cooks", map[string]any{"name": "mail", "attachments": []string{md, "example:zzz_daily"}, "staged": staged}, &e); code != http.StatusTeapot {
		t.Fatalf("start: %d %v", code, e)
	}
	kinds := []string{}
	for _, a := range got.Attachments {
		kinds = append(kinds, a.Kind)
	}
	if strings.Join(kinds, ",") != "text,recipe,image,file,text" || got.RecipeDir != filepath.Join(c.home, "drafts", "mail") || got.Attachments[1].Path != exampleDir(t) {
		t.Fatalf("request %+v", got)
	}
	// An installed recipe is attached by its name.
	if _, err := c.s.library().Install(writeZip(t, packed(t, exampleDir(t))), false); err != nil {
		t.Fatal(err)
	}
	if code := c.do("POST", "/api/cooks", map[string]any{"name": "zzz_copy", "task": "change the team", "attachments": []string{"zzz_daily"}}, &e); code != http.StatusTeapot || got.Attachments[0].Kind != harness.AttachRecipe || got.Attachments[0].Path != "zzz_daily" {
		t.Fatalf("installed base: %d %v %+v", code, e, got.Attachments)
	}
	for _, body := range []map[string]any{
		{"name": "x", "task": "t", "staged": []string{"../etc/passwd"}},
		{"name": "x", "task": "t", "staged": []string{stage + "/0123456789abcdef"}},
		{"name": "x", "task": "t", "staged": []string{folder.Attachments[0].Ref + "/../../x"}},
		{"name": "x", "task": "t", "attachments": []string{"example:nope"}},
		{"name": "x", "task": "t", "session": "cooks/x/1", "staged": staged},
	} {
		if code := c.do("POST", "/api/cooks", body, &e); code == http.StatusTeapot || code == 200 {
			t.Fatalf("%v accepted: %d", body, code)
		}
	}
}

func writeZip(t *testing.T, data []byte) string {
	p := filepath.Join(t.TempDir(), "r.zip")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// Pasted paths are typed for their chips, a base recipe with its preview.
func TestTypePaths(t *testing.T) {
	c := newConsole(t)
	md := filepath.Join(t.TempDir(), "task.md")
	os.WriteFile(md, []byte("x"), 0o644)
	exe := writeExe(t, "Game.exe")
	var out struct {
		Attachments []struct {
			Given string      `json:"given"`
			View  *stagedView `json:"attachment"`
			Error string      `json:"error"`
		} `json:"attachments"`
	}
	if code := c.do("POST", "/api/cooks/attachments", map[string]any{"paths": []string{`"` + md + `"`, exe, "example:zzz_daily", filepath.Join(t.TempDir(), "missing.md")}}, &out); code != 200 {
		t.Fatalf("type: %d", code)
	}
	a := out.Attachments
	if len(a) != 4 || a[0].View.Kind != harness.AttachText || a[0].View.Ref != md || a[1].View.Kind != harness.AttachExecutable ||
		a[2].View.Kind != harness.AttachRecipe || a[2].View.Base.Name != "zzz_daily" || a[2].View.Ref != "example:zzz_daily" || a[3].Error == "" {
		t.Fatalf("typed %+v", a)
	}
}

// A run's evidence is typed as a run by its directory and by its bare id
// (the Library's and the Run page's 修订), with where it failed; the
// start request carries it, and the dry run leaves it out.
func TestRunsAreTypedForRevision(t *testing.T) {
	c := newConsole(t)
	id := "20261031T101500Z-3f9a1c2e"
	dir := filepath.Join(c.home, "runs", "zzz_daily", id)
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "run.json"), []byte(`{"recipe":"zzz_daily","started":"2026-10-31T10:15:00+08:00","passed":false,"error":"Lottery failed",
		"entries":[{"index":0,"name":"Video","pass":1,"outcome":"passed"},{"index":1,"name":"Lottery","pass":1,"outcome":"failed","report":{"failed_node":"Lottery.Claim","failed_text":"no box"}}]}`), 0o600)
	pass := filepath.Join(dir, "entries", "02-Lottery-1")
	os.MkdirAll(pass, 0o700)
	os.WriteFile(filepath.Join(pass, "run.json"), []byte(`{"run_id":"02-Lottery-1","success":false}`), 0o600)
	var out struct {
		Attachments []struct {
			View  *stagedView `json:"attachment"`
			Error string      `json:"error"`
		} `json:"attachments"`
	}
	if code := c.do("POST", "/api/cooks/attachments", map[string]any{"paths": []string{dir, id, pass}}, &out); code != 200 {
		t.Fatalf("type: %d", code)
	}
	a := out.Attachments
	for _, v := range a[:2] {
		if v.View == nil || v.View.Kind != harness.AttachRun || v.View.Path != dir || v.View.Run == nil || v.View.Run.ID != id ||
			v.View.Run.Failed != "Lottery 第 1 遍 · 节点 Lottery.Claim：no box" || v.View.Run.Entries != 2 {
			t.Fatalf("typed run %+v", v)
		}
	}
	if a[1].View.Ref != id || a[2].View != nil || !strings.Contains(a[2].Error, "entry pass") {
		t.Fatalf("bare id or entry pass %+v", a)
	}
	got := captureCook(c)
	var e map[string]any
	if code := c.do("POST", "/api/cooks", map[string]any{"name": "zzz_fix", "task": "fix the claim", "attachments": []string{"example:zzz_daily", id}}, &e); code != http.StatusTeapot ||
		len(got.Attachments) != 2 || got.Attachments[1].Kind != harness.AttachRun || got.Attachments[1].Path != dir {
		t.Fatalf("start: %d %v %+v", code, e, got.Attachments)
	}
	if dryRunTakes(got.Attachments[1]) || dryRunTakes(got.Attachments[0]) || !dryRunTakes(harness.Attachment{Kind: harness.AttachText}) {
		t.Fatal("the dry run takes a run or a base")
	}
}
