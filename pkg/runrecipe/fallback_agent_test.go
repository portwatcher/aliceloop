package runrecipe

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/config"
)

// A coding agent as the LLM needs no key, no ledger ceiling and no price:
// the fallback is on with the agent's own turns, the ledger is not opened,
// and the one thing that turns it off is a CLI that cannot be found.
func TestFallbackWithACodingAgentNeedsNoKeyOrPrice(t *testing.T) {
	c := baseConfig(t)
	c.LLMProvider, c.APIKey, c.BudgetUSD, c.Model = config.LLMProviderClaudeCode, "", 0, "mystery-9"
	c.AgentPath = filepath.Join(t.TempDir(), "absent")
	f := ModelFallback(context.Background(), c)
	if f.Off == "" || !strings.Contains(f.Off, "agent_path") || f.Decider != nil {
		t.Fatalf("missing CLI: %+v", f)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c.AgentPath, c.AgentModel = exe, "sonnet"
	f = ModelFallback(context.Background(), c)
	if f.Off != "" || f.guard != nil || f.Escalation != "n/a" || f.ComputerUse != "llm" || f.Model != "claude_code/sonnet" || f.Decider.Name() != "llm/capped" || len(f.Resolvers) != 2 {
		t.Fatalf("agent fallback: %+v", f)
	}
	if r := f.Record(context.Background()); r.ChargedUSD != 0 || r.Model != "claude_code/sonnet" || r.Off != "" {
		t.Fatalf("record %+v", r)
	}
	if !strings.Contains(FallbackStatus(c), "model claude_code/sonnet") {
		t.Fatal(FallbackStatus(c))
	}
	// A Jev-like first decider escalates to the agent, still without a ledger.
	c.DecisionProvider, c.JevEndpoint = config.ProviderJev, "https://jev.example/v1/systemone"
	if f = ModelFallback(context.Background(), c); f.Off != "" || f.guard != nil || f.Escalation != "llm" || f.escalator == nil {
		t.Fatalf("jev then agent: %+v", f)
	}
	// OpenAI Decisions still posts to base_url with the API key: without one it is off, whatever the agent.
	c.DecisionProvider = config.ProviderDecisions
	if f = ModelFallback(context.Background(), c); !strings.Contains(f.Off, "no API key") {
		t.Fatalf("decisions with an agent: %+v", f)
	}
}
