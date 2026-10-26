package planner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// secretContents is written into attachment files; no request may carry it.
const secretContents = "ATTACHMENT-CONTENTS-NEVER-SENT"

func writeAttachments(t *testing.T, manifest string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"templates/bench.png", "routes/daily.json"} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(secretContents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

const validManifest = `{"attachments": [
  {"name": "bench_icon", "kind": "template", "path": "templates/bench.png", "description": "Crafting bench map icon.", "coverage": "Teyvat map at default zoom"},
  {"name": "routes", "kind": "route", "path": "routes", "description": "Daily route files; daily.json is the commission loop.", "coverage": "Mondstadt and Liyue"}
]}`

func TestLoadAttachmentsValidatesManifest(t *testing.T) {
	a, err := LoadAttachments(writeAttachments(t, validManifest))
	if err != nil || len(a.Items) != 2 || a.Items[1].Path != "routes" {
		t.Fatalf("valid manifest rejected: %+v %v", a, err)
	}
	entry := func(fields string) string { return `{"attachments": [` + fields + `]}` }
	for name, manifest := range map[string]string{
		"empty":           `{"attachments": []}`,
		"unknown field":   `{"attachments": [], "extra": 1}`,
		"missing file":    entry(`{"name": "x", "kind": "map", "path": "maps/teyvat.png", "description": "Map.", "coverage": "All"}`),
		"escaping path":   entry(`{"name": "x", "kind": "map", "path": "../outside.png", "description": "Map.", "coverage": "All"}`),
		"absolute path":   entry(`{"name": "x", "kind": "map", "path": "/etc/passwd", "description": "Map.", "coverage": "All"}`),
		"unknown kind":    entry(`{"name": "x", "kind": "video", "path": "routes", "description": "Map.", "coverage": "All"}`),
		"bad name":        entry(`{"name": "has space", "kind": "route", "path": "routes", "description": "Routes.", "coverage": "All"}`),
		"two lines":       entry(`{"name": "x", "kind": "route", "path": "routes", "description": "Routes.\nMore.", "coverage": "All"}`),
		"no coverage":     entry(`{"name": "x", "kind": "route", "path": "routes", "description": "Routes.", "coverage": " "}`),
		"duplicate names": entry(`{"name": "x", "kind": "route", "path": "routes", "description": "R.", "coverage": "A"}, {"name": "x", "kind": "template", "path": "templates/bench.png", "description": "T.", "coverage": "A"}`),
		"not JSON":        `attachments: []`,
	} {
		if _, err := LoadAttachments(writeAttachments(t, manifest)); err == nil {
			t.Errorf("%s: manifest accepted", name)
		}
	}
	if _, err := LoadAttachments(t.TempDir()); err == nil {
		t.Error("directory without a manifest accepted")
	}
}

// TestCompileSendsManifestNotContents: the model sees attachment metadata
// and refs, never file contents, and the result may only reference files the
// manifest covers.
func TestCompileSendsManifestNotContents(t *testing.T) {
	a, err := LoadAttachments(writeAttachments(t, validManifest))
	if err != nil {
		t.Fatal(err)
	}
	a.Ref = "../assets/genshin"
	recipeWith := func(template string) string {
		return strings.Replace(repairValidRecipe, "    screen: {type: screen_text, rect: [0, 0, 1, 1]}", "    screen: {type: screen_text, rect: [0, 0, 1, 1]}\n    bench: {type: template, template: "+template+", rect: [0, 0, 1, 1]}", 1)
	}
	reply := recipeWith("../assets/genshin/templates/bench.png")
	bodies, s := structuredServer(t, "chat/completions", "stop", func(body []byte) string { return strictReply(t, body, reply) })
	p := Planner{BaseURL: s.URL, Model: "offline"}
	r, err := p.CompileWithOptions(context.Background(), "Walk to the bench", CompileOptions{Attachments: a})
	if err != nil || r.Perception.ROIs["bench"].Template != "../assets/genshin/templates/bench.png" {
		t.Fatalf("attachment reference rejected: %v", err)
	}
	body := string((*bodies)[0])
	if strings.Contains(body, secretContents) {
		t.Fatal("attachment contents reached the model")
	}
	var request struct {
		Messages []struct {
			Content any `json:"content"`
		} `json:"messages"`
	}
	if err = json.Unmarshal((*bodies)[0], &request); err != nil {
		t.Fatal(err)
	}
	manifest, _ := request.Messages[1].Content.(string)
	for _, want := range []string{"never file contents", "bench_icon (template) ref: ../assets/genshin/templates/bench.png: Crafting bench map icon. Coverage: Teyvat map at default zoom", "routes (route) ref: ../assets/genshin/routes"} {
		if !strings.Contains(manifest, want) {
			t.Fatalf("manifest message lacks %q:\n%s", want, manifest)
		}
	}
	for name, ref := range map[string]string{
		"missing file":      "../assets/genshin/templates/missing.png",
		"outside manifest":  "../assets/genshin/manifest.json",
		"escaping":          "../assets/genshin/../secret.png",
		"file in directory": "../assets/genshin/routes/daily.json",
	} {
		reply = recipeWith(ref)
		_, err = p.CompileWithOptions(context.Background(), "Walk to the bench", CompileOptions{Attachments: a})
		if (err == nil) != (name == "file in directory") {
			t.Errorf("%s: err=%v", name, err)
		}
	}
}
