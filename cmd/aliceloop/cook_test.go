package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/harness/maabackend"
)

func TestCookRefusesBadArgumentsAndCaps(t *testing.T) {
	c := config.Config{}
	for _, args := range [][]string{
		{"a", "b"},
		{"--task", "t.txt", "--prompt", "x"},
		{"--resume", "--attach", "x.md"},
		{"--session", "20261030T000000Z-00000000"},
		{"--dry-run", "--prompt", "x"},
		{"--from", "zzz_daily"},
	} {
		if err := cookRecipe(context.Background(), args, c); err == nil {
			t.Fatalf("%v accepted", args)
		}
	}
	for _, flag := range []string{"--budget-usd=0", "--max-tool-calls=0", "--timeout=0s", "--max-output-tokens=10"} {
		if err := cookRecipe(context.Background(), []string{t.TempDir(), flag}, c); err == nil {
			t.Fatalf("%s accepted", flag)
		}
	}
	if _, err := maabackend.Model(config.Config{BaseURL: "https://api.openai.com/v1", Model: "gpt-6-astra"}); err == nil || !strings.Contains(err.Error(), "no API key") {
		t.Fatalf("no key: %v", err)
	}
	if err := execute(context.Background(), []string{"build", "x"}); err == nil || !strings.Contains(err.Error(), "aliceloop cook") {
		t.Fatalf("build: %v", err)
	}
}

func TestCookRecipeDirRules(t *testing.T) {
	c := config.Config{BaseURL: "https://api.openai.com/v1", Model: "gpt-6-astra"}
	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "notes.txt"), nil, 0o600)
	err := cookRecipe(context.Background(), []string{other, "--prompt", "x"}, c)
	if err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatalf("non-empty directory: %v", err)
	}
	base, _ := filepath.Abs(filepath.Join("..", "..", "examples", "zzz_daily"))
	err = cookRecipe(context.Background(), []string{base, "--attach", base, "--prompt", "x"}, c)
	if err == nil || !strings.Contains(err.Error(), "already holds a recipe") {
		t.Fatalf("derive into a recipe: %v", err)
	}
	// An empty directory and a recipe directory pass the rules and stop at
	// the missing key, before any request.
	for _, dir := range []string{t.TempDir(), filepath.Join(t.TempDir(), "new"), base} {
		if err := cookRecipe(context.Background(), []string{dir, "--prompt", "x"}, c); err == nil || !strings.Contains(err.Error(), "no API key") {
			t.Fatalf("%s: %v", dir, err)
		}
	}
	err = cookRecipe(context.Background(), []string{t.TempDir(), "--attach", filepath.Join(other, "missing.md"), "--prompt", "x"}, c)
	if err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Fatalf("missing attachment: %v", err)
	}
}

func TestGameFlagAnswersThePathQuestion(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "Game.exe")
	os.WriteFile(exe, []byte("MZ"), 0o600)
	c, err := cookClarifier("", exe)
	if err != nil {
		t.Fatal(err)
	}
	req := clarify.Request{Round: 1, Questions: []clarify.Question{{ID: "exe", Question: "Where?", Kind: clarify.KindPath}}}
	answers, err := c.Ask(context.Background(), req)
	if err != nil || answers[0].Text != exe {
		t.Fatalf("answers %+v: %v", answers, err)
	}
	req.Questions = append(req.Questions, clarify.Question{ID: "team", Question: "Which team?"})
	if _, err := (presetPath{path: exe}).Ask(context.Background(), req); err == nil {
		t.Fatal("a text question was answered without a user")
	}
}

// --attach takes a run by its directory or by its id under
// ~/.aliceloop/runs, and the banner names where the run failed.
func TestCookAttachesARun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	id := "20261031T101500Z-3f9a1c2e"
	dir := filepath.Join(home, ".aliceloop", "runs", "zzz_daily", id)
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "run.json"), []byte(`{"recipe":"zzz_daily","entries":[{"index":0,"name":"Lottery","pass":1,"outcome":"failed","report":{"failed_node":"Lottery.Claim"}}],"passed":false}`), 0o600)
	for _, p := range []string{dir, id} {
		atts, err := attachAll([]string{p})
		if err != nil || len(atts) != 1 || atts[0].Kind != harness.AttachRun || atts[0].Path != dir {
			t.Fatalf("%s: %+v %v", p, atts, err)
		}
	}
	if !installedOrRun(id) || installedOrRun("20261030T000000Z-00000000") {
		t.Fatal("a pasted run id is not recognised")
	}
	atts, _ := attachAll([]string{id})
	var out strings.Builder
	cookBanner(&out, harness.Endpoint{Model: "gpt-6-astra"}, config.Config{}, harness.Options{Attachments: atts, Caps: harness.DefaultCaps()})
	if !strings.Contains(out.String(), "Revising from run "+id+" (failed at Lottery/Lottery.Claim).") {
		t.Fatalf("banner %s", out.String())
	}
	// A recipe directory with a run attached continues the recipe.
	base, _ := filepath.Abs(filepath.Join("..", "..", "examples", "zzz_daily"))
	if state, err := harness.CheckRecipeDir(base, hasRecipe(atts)); err != nil || state != harness.DirContinue {
		t.Fatalf("continue with a run: %s %v", state, err)
	}
}
