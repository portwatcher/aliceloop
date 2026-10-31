package webui

import (
	"archive/zip"
	"bytes"
	"mime/multipart"
	"os"
	"path/filepath"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type multipartBody struct {
	data  []byte
	ctype string
}

func fileUpload(t *testing.T, name string, data []byte) *multipartBody {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	f, err := w.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	f.Write(data)
	w.Close()
	return &multipartBody{data: buf.Bytes(), ctype: w.FormDataContentType()}
}

func packed(t *testing.T, dir string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if _, err := recipe.Pack(dir, &buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// zipOf builds an archive from name → content pairs.
func zipOf(t *testing.T, files ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for i := 0; i+1 < len(files); i += 2 {
		f, err := w.Create(files[i])
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(files[i+1]))
	}
	w.Close()
	return buf.Bytes()
}

type recipeList struct {
	Recipes []recipeView `json:"recipes"`
}

func TestLibraryImportListExportRemove(t *testing.T) {
	c := newConsole(t)
	zzz := packed(t, filepath.Join("..", "..", "examples", "zzz_daily"))
	var got recipeView
	if code := c.do("POST", "/api/recipes/import", fileUpload(t, "zzz.zip", zzz), &got); code != 200 || got.Name != "zzz_daily" || got.Source != "installed" {
		t.Fatalf("import: %d %+v", code, got)
	}
	var e map[string]any
	if code := c.do("POST", "/api/recipes/import", fileUpload(t, "zzz.zip", zzz), &e); code != 409 {
		t.Fatalf("reimport without force: %d %v", code, e)
	}
	if code := c.do("POST", "/api/recipes/import?force=1", zzz, &got); code != 200 {
		t.Fatalf("raw-body reimport with force: %d", code)
	}
	// A finished run of the recipe is its last run.
	runDir := filepath.Join(c.home, "runs", "zzz_daily", "20261029T010000Z-00000000")
	os.MkdirAll(runDir, 0o700)
	os.WriteFile(filepath.Join(runDir, "run.json"), []byte(`{"recipe":"zzz_daily","started":"2026-10-29T01:00:00Z","ended":"2026-10-29T01:05:00Z","passed":false,"error":"Domain failed",
		"entries":[{"index":0,"name":"Video","pass":1,"outcome":"passed"},{"index":1,"name":"Domain","pass":2,"outcome":"failed","report":{"failed_node":"Domain.Enter","failed_text":"no box for 进入"}}]}`), 0o600)
	var list recipeList
	if code := c.do("GET", "/api/recipes", nil, &list); code != 200 {
		t.Fatalf("list: %d", code)
	}
	byRef := map[string]recipeView{}
	for _, r := range list.Recipes {
		byRef[r.Ref] = r
	}
	in, ex := byRef["zzz_daily"], byRef["example:genshin_daily"]
	if in.Game.ID != "zenless_zone_zero" || in.Game.WindowTitle == "" || len(in.ClientSize) != 2 || len(in.Entries) == 0 || in.InstalledAt == "" {
		t.Fatalf("installed %+v", in)
	}
	if in.LastRun == nil || in.LastRun.Passed || in.LastRun.Error != "Domain failed" || in.LastRun.Dir != runDir ||
		in.LastRun.Failed != "Domain 第 2 遍 · 节点 Domain.Enter：no box for 进入" {
		t.Fatalf("last run %+v", in.LastRun)
	}
	if ex.Source != "example" || ex.Game.ID != "genshin_impact" || byRef["example:zzz_daily"].Ref == "" {
		t.Fatalf("examples %+v", list.Recipes)
	}
	var archive []byte
	if code := c.do("GET", "/api/recipes/zzz_daily/export", nil, &archive); code != 200 {
		t.Fatalf("export: %d", code)
	}
	tmp := filepath.Join(t.TempDir(), "x.zip")
	os.WriteFile(tmp, archive, 0o600)
	if l, err := recipe.Unpack(tmp, filepath.Join(t.TempDir(), "out")); err != nil || l.Name != "zzz_daily" {
		t.Fatalf("exported archive: %v", err)
	}
	if code := c.do("GET", "/api/recipes/example:genshin_daily/export", nil, &archive); code != 200 {
		t.Fatalf("export example: %d", code)
	}
	for _, tc := range []struct {
		ref  string
		want int
	}{{"example:zzz_daily", 400}, {"nope", 404}, {"zzz_daily", 200}, {"zzz_daily", 404}} {
		if code := c.do("DELETE", "/api/recipes/"+tc.ref, nil, &e); code != tc.want {
			t.Fatalf("delete %s: %d, want %d (%v)", tc.ref, code, tc.want, e)
		}
	}
}

// Import goes through the library's unpack checks: traversal, foreign
// files and non-zips are refused and nothing is installed.
func TestLibraryRefusesUnsafeArchives(t *testing.T) {
	c := newConsole(t)
	manifest, err := os.ReadFile(filepath.Join("..", "..", "examples", "zzz_daily", recipe.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	for name, archive := range map[string][]byte{
		"traversal": zipOf(t, recipe.ManifestFile, string(manifest), "../evil.txt", "x"),
		"absolute":  zipOf(t, recipe.ManifestFile, string(manifest), "/etc/evil", "x"),
		"foreign":   zipOf(t, recipe.ManifestFile, string(manifest), "notes/secret.txt", "x"),
		"not a zip": []byte("hello"),
	} {
		var e map[string]any
		if code := c.do("POST", "/api/recipes/import", fileUpload(t, name+".zip", archive), &e); code != 400 || e["error"] == "" {
			t.Errorf("%s: %d %v", name, code, e)
		}
	}
	var list recipeList
	c.do("GET", "/api/recipes", nil, &list)
	for _, r := range list.Recipes {
		if r.Source == "installed" {
			t.Fatalf("installed %s from an unsafe archive", r.Name)
		}
	}
}

func TestGamesRememberAnExistingFile(t *testing.T) {
	c := newConsole(t)
	exe := writeExe(t, "ZenlessZoneZero.exe")
	var e map[string]any
	for _, body := range []map[string]string{
		{"id": "zenless_zone_zero", "path": filepath.Join(t.TempDir(), "missing.exe")},
		{"id": "zenless_zone_zero", "path": "relative.exe"},
		{"id": "zenless_zone_zero", "path": filepath.Dir(exe)},
		{"id": "Bad Id", "path": exe},
	} {
		if code := c.do("PUT", "/api/games", body, &e); code != 400 {
			t.Fatalf("%v accepted: %d", body, code)
		}
	}
	if code := c.do("PUT", "/api/games", map[string]string{"id": "zenless_zone_zero", "path": `"` + exe + `"`}, &e); code != 200 || e["path"] != exe {
		t.Fatalf("put: %d %v", code, e)
	}
	var games struct {
		Games []gameView `json:"games"`
	}
	c.do("GET", "/api/games", nil, &games)
	found := false
	for _, g := range games.Games {
		if g.ID == "zenless_zone_zero" {
			found = g.Path == exe && g.Exists && len(g.Recipes) > 0 && g.Title != ""
		}
	}
	if !found {
		t.Fatalf("games %+v", games)
	}
}
