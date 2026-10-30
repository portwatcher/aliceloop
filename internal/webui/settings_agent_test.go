package webui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/agentcli"
	"github.com/portwatcher/aliceloop/pkg/config"
)

// The coding-agent way: llm_provider claude_code or codex, saved beside
// the API fields, with the agent's status instead of a price; a CLI that
// cannot be found is reported, never guessed around.
func TestSettingsCodingAgentModeReportsTheAgentInsteadOfAPrice(t *testing.T) {
	withoutEnv(t)
	c := newConsole(t)
	c.writeConfig("model: gpt-6-astra\nllm_api: responses\nreasoning_effort: low\n")
	absent := filepath.Join(t.TempDir(), "claude-absent")
	var v settingsView
	if code := c.do("PUT", "/api/settings/profiles/default", map[string]any{"kind": "claude_code", "agent_path": absent, "agent_model": "sonnet"}, &v); code != 200 {
		t.Fatalf("put: %d %+v", code, v)
	}
	if f := v.Fields["llm_provider"]; f.Value != "claude_code" || f.Source != config.SourceFile || f.Env != "ALICELOOP_LLM_PROVIDER" {
		t.Fatalf("provider %+v", f)
	}
	if len(v.Profiles) != 1 || v.Profiles[0].SignedIn == "" || v.Profiles[0].Key != "" {
		t.Fatalf("agent profile %+v", v.Profiles)
	}
	if v.Price != nil || v.PriceError != "" || !v.Unmetered || v.Agent == nil || v.Agent.Kind != agentcli.KindClaudeCode || !strings.Contains(v.Agent.Error, "agent_path") || v.Agent.Install == "" {
		t.Fatalf("agent view %+v %+v", v, v.Agent)
	}
	if !strings.HasPrefix(v.Fallback, "off: ") || !strings.Contains(v.Fallback, "agent_path") {
		t.Fatalf("fallback %q", v.Fallback)
	}
	file := c.readConfig()
	for _, want := range []string{"kind: claude_code", "agent_model: sonnet", "model: gpt-6-astra"} {
		if !strings.Contains(file, want) {
			t.Fatalf("%q missing from\n%s", want, file)
		}
	}
	// The connection test starts the CLI, so a missing one fails before anything else.
	var tested map[string]any
	if code := c.do("POST", "/api/settings/test", map[string]any{}, &tested); code != 400 || !strings.Contains(tested["error"].(string), "agent_path") {
		t.Fatalf("test: %d %v", code, tested)
	}
	// Every supported agent is reported for the chooser.
	var agents map[string]agentcli.Status
	if code := c.do("GET", "/api/settings/agents", nil, &agents); code != 200 || len(agents) != 2 || agents["codex"].Kind != agentcli.KindCodex || agents["claude_code"].Error == "" {
		t.Fatalf("agents: %d %+v", code, agents)
	}
	// An unknown provider and a model name that is not one are refused.
	var e map[string]any
	for _, bad := range []map[string]any{{"kind": "gemini"}, {"agent_model": "two words"}} {
		if code := c.do("PUT", "/api/settings/profiles/default", bad, &e); code != 400 || c.readConfig() != file {
			t.Fatalf("%v: %d %v", bad, code, e)
		}
	}
	// Back to the API way: the price rules apply again.
	var again settingsView
	if code := c.do("PUT", "/api/settings/profiles/default", map[string]any{"kind": "", "agent_path": "", "agent_model": ""}, &again); code != 200 || again.Agent != nil || again.Unmetered || again.Price == nil || strings.Contains(c.readConfig(), "agent_") {
		t.Fatalf("api again: %d %+v\n%s", code, again, c.readConfig())
	}
}
