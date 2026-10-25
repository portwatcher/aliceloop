package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolatedConfig(t *testing.T, content string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, entry := range os.Environ() {
		name := strings.SplitN(entry, "=", 2)[0]
		if strings.HasPrefix(name, "ALICELOOP_") {
			value := os.Getenv(name)
			os.Unsetenv(name)
			t.Cleanup(func() { os.Setenv(name, value) })
		}
	}
	if err := os.MkdirAll(HomeDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(HomeDir(), "config.yaml"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestPrivateKeyFileAndEnvironmentPrecedence(t *testing.T) {
	home := isolatedConfig(t, "api_key_file: ~/secret\nmodel: gpt-6-astra\nllm_api: responses\nreasoning_effort: low\ndecision_provider: openai_decisions\n")
	if err := os.WriteFile(filepath.Join(home, "secret"), []byte("fixture-key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load()
	if err != nil || c.APIKey != "fixture-key" || c.DecisionModel != "gpt-6-luna" || c.PlannerWebSearch {
		t.Fatalf("file config: %v", err)
	}
	t.Setenv("ALICELOOP_API_KEY", "override")
	t.Setenv("ALICELOOP_API_KEY_FILE", filepath.Join(home, "absent"))
	t.Setenv("ALICELOOP_DECISION_TIMEOUT_MS", "1200")
	c, err = Load()
	if err != nil || c.APIKey != "override" || c.DecisionTimeout().Milliseconds() != 1200 {
		t.Fatalf("override: %v", err)
	}
}

func TestRejectUnsupportedProvidersModelsAndTimeouts(t *testing.T) {
	for _, content := range []string{
		"llm_api: unknown", "decision_provider: unknown", "decision_provider: openai_decisions\ndecision_model: gpt-6-astra",
		"model: gpt-6-astra", "model: gpt-6-astra\nllm_api: responses\nreasoning_effort: none", "reasoning_effort: unknown",
		"decision_timeout_ms: 0", "decision_timeout_ms: 60001", "api_key_file: absent",
		"planner_web_search: true", "planner_web_search: true\nllm_api: chat_completions",
	} {
		t.Run(content, func(t *testing.T) {
			isolatedConfig(t, content)
			if _, err := Load(); err == nil {
				t.Fatal("accepted invalid config")
			}
		})
	}
}

func TestPlannerWebSearchWithResponses(t *testing.T) {
	isolatedConfig(t, "llm_api: responses\nplanner_web_search: true\n")
	if c, err := Load(); err != nil || !c.PlannerWebSearch {
		t.Fatalf("web search config: %+v %v", c, err)
	}
}
