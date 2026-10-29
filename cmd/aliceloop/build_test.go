package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/harness/maabackend"
)

func TestBuildRefusesMissingDirAndBadCaps(t *testing.T) {
	c := config.Config{}
	if err := buildRecipe(context.Background(), nil, c); err == nil || !strings.Contains(err.Error(), "usage: aliceloop build") {
		t.Fatalf("no dir: %v", err)
	}
	for _, flag := range []string{"--budget-usd=0", "--max-tool-calls=0", "--timeout=0s", "--max-output-tokens=10"} {
		if err := buildRecipe(context.Background(), []string{t.TempDir(), flag}, c); err == nil {
			t.Fatalf("%s accepted", flag)
		}
	}
	if _, err := maabackend.Model(config.Config{BaseURL: "https://api.openai.com/v1", Model: "gpt-6-astra"}); err == nil || !strings.Contains(err.Error(), "no API key") {
		t.Fatalf("no key: %v", err)
	}
}

func TestGameFlagAnswersThePathQuestion(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "Game.exe")
	os.WriteFile(exe, []byte("MZ"), 0o600)
	c, err := buildClarifier("", exe)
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
