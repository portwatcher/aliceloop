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
	if err != nil || c.APIKey != "fixture-key" || c.DecisionModelName() != "gpt-6-luna" || c.PlannerWebSearch {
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
		"llm_provider: gemini", "llm_provider: claude_code\nagent_model: 'a b'",
		"decision_provider: clef\njev_endpoint: https://x.example/run\ndecision_model: jev-latest", "decision_provider: jev", "escalation: maybe", "computer_use: sometimes",
		"model: gpt-6-astra", "model: gpt-6-astra\nllm_api: responses\nreasoning_effort: none", "reasoning_effort: unknown",
		"decision_timeout_ms: 0", "decision_timeout_ms: 60001", "api_key_file: absent",
		"planner_web_search: true", "planner_web_search: true\nllm_api: chat_completions",
		"budget_usd: -1", "budget_usd: .nan", "budget_usd: .inf",
		"stop_hotkey: Hyper+P", "stop_hotkey: F25",
	} {
		t.Run(content, func(t *testing.T) {
			isolatedConfig(t, content)
			if _, err := Load(); err == nil {
				t.Fatal("accepted invalid config")
			}
		})
	}
}

func TestBudgetDefaultsAndEnvironmentPrecedence(t *testing.T) {
	isolatedConfig(t, "")
	c, err := Load()
	if err != nil || c.BudgetUSD != 0 || c.SpendLedger != "~/.aliceloop/spend.json" {
		t.Fatalf("budget defaults: %+v %v", c, err)
	}
	if path, err := c.SpendLedgerPath(); err != nil || path != filepath.Join(HomeDir(), "spend.json") {
		t.Fatalf("default budget path: %q %v", path, err)
	}
	if err := os.WriteFile(filepath.Join(HomeDir(), "config.yaml"), []byte("budget_usd: 18\nspend_ledger: ~/job-spend.json\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err = Load()
	if err != nil || c.BudgetUSD != 18 || c.SpendLedger != "~/job-spend.json" {
		t.Fatalf("configured budget: %+v %v", c, err)
	}
	t.Setenv("ALICELOOP_BUDGET_USD", "17.5")
	t.Setenv("ALICELOOP_SPEND_LEDGER", "alternate.json")
	c, err = Load()
	if err != nil || c.BudgetUSD != 17.5 || c.SpendLedger != "alternate.json" {
		t.Fatalf("budget environment: %+v %v", c, err)
	}
	for _, value := range []string{"invalid", "NaN", "+Inf", "-1"} {
		t.Setenv("ALICELOOP_BUDGET_USD", value)
		if _, err := Load(); err == nil {
			t.Fatalf("accepted invalid budget environment %q", value)
		}
	}
}

func TestSpendLedgerDoesNotFallbackWithoutHome(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if _, err := (Config{}).SpendLedgerPath(); err == nil {
		t.Fatal("default ledger silently fell back without a home directory")
	}
	if path, err := (Config{SpendLedger: "explicit.json"}).SpendLedgerPath(); err != nil || path != "explicit.json" {
		t.Fatalf("explicit ledger should not require a home: %q %v", path, err)
	}
}

func TestPlannerWebSearchWithResponses(t *testing.T) {
	isolatedConfig(t, "llm_api: responses\nplanner_web_search: true\n")
	if c, err := Load(); err != nil || !c.PlannerWebSearch {
		t.Fatalf("web search config: %+v %v", c, err)
	}
}

// A coding agent as the provider: its keys load from the file and the
// environment, and the model name it reports names the agent.
func TestCodingAgentProviderSettings(t *testing.T) {
	isolatedConfig(t, "llm_provider: codex\nagent_model: gpt-6-astra\nagent_path: ~/bin/codex\n")
	c, src, err := LoadPath(Path())
	if err != nil || !c.AgentProvider() || c.LLMProviderName() != LLMProviderCodex || c.LLMModelName() != "codex/gpt-6-astra" || src.Of("agent_path") != SourceFile {
		t.Fatalf("file: %+v %v", c, err)
	}
	t.Setenv("ALICELOOP_LLM_PROVIDER", "claude_code")
	t.Setenv("ALICELOOP_AGENT_MODEL", "")
	c, src, err = LoadPath(Path())
	if err != nil || c.LLMProviderName() != LLMProviderClaudeCode || c.LLMModelName() != "claude_code (its default model)" || src.Of("llm_provider") != SourceEnv {
		t.Fatalf("env: %+v %v", c, err)
	}
	if c, _, err := Parse(nil, func(string) (string, bool) { return "", false }); err != nil || c.AgentProvider() || c.LLMProviderName() != LLMProviderAPI || c.LLMModelName() != "gpt-4o-mini" {
		t.Fatalf("default: %+v %v", c, err)
	}
}
