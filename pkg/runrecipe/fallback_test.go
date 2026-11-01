package runrecipe

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func baseConfig(t *testing.T) config.Config {
	t.Helper()
	c, _, err := config.Parse(nil, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	c.APIKey, c.Model, c.BudgetUSD = "k", "gpt-6-luna", 5
	c.SpendLedger = filepath.Join(t.TempDir(), "spend.json")
	return c
}

func TestFallbackIsOffWithoutAKeyACapOrAPrice(t *testing.T) {
	c := baseConfig(t)
	for name, mutate := range map[string]func(*config.Config){
		"no key":         func(c *config.Config) { c.APIKey = "" },
		"run cap 0":      func(c *config.Config) { c.RunBudgetUSD = 0 },
		"calls 0":        func(c *config.Config) { c.RunModelCalls = 0 },
		"no ledger cap":  func(c *config.Config) { c.BudgetUSD = 0 },
		"unpriced model": func(c *config.Config) { c.Model = "mystery-9" },
		"jev unset":      func(c *config.Config) { c.DecisionProvider = config.ProviderJev },
	} {
		cc := c
		mutate(&cc)
		f := ModelFallback(context.Background(), cc)
		if f.Off == "" || f.Decider != nil || f.Resolvers != nil {
			t.Fatalf("%s: %+v", name, f)
		}
		if !strings.HasPrefix(FallbackStatus(cc), "off: ") {
			t.Fatalf("%s: status %q", name, FallbackStatus(cc))
		}
		if r := f.Record(context.Background()); r.Off == "" || r.Calls != 0 {
			t.Fatalf("%s: record %+v", name, r)
		}
	}
	var none *Fallback
	if none.Record(context.Background()) != nil || !strings.Contains(none.String(), "off") {
		t.Fatal("nil fallback")
	}
}

// decision_images decides whether AliceDecide's question carries the frame; a
// blocker's recoveries keep theirs either way.
func TestDecideFramesFollowDecisionImages(t *testing.T) {
	c := baseConfig(t)
	takesFrames := func(d decider.Decider) bool {
		_, ok := d.(decider.VisualDecider)
		return ok
	}
	f := ModelFallback(context.Background(), c)
	if f.Off != "" || !c.DecisionImages || !takesFrames(f.Decider) || !takesFrames(f.model.Decider) {
		t.Fatalf("images on: %+v", f)
	}
	c.DecisionImages = false
	f = ModelFallback(context.Background(), c)
	if f.Off != "" || takesFrames(f.Decider) || !takesFrames(f.model.Decider) {
		t.Fatalf("images off: %+v", f)
	}
	if f.Decider.Name() != "llm/capped" {
		t.Fatalf("name %s", f.Decider.Name())
	}
}

func TestFallbackBuildsACappedDeciderAndAModelResolver(t *testing.T) {
	c := baseConfig(t)
	f := ModelFallback(context.Background(), c)
	if f.Off != "" || f.Decider == nil || len(f.Resolvers) != 2 || f.Provider != config.ProviderLLM || f.Model != "gpt-6-luna" || f.BudgetUSD != 0.5 || f.MaxCalls != 20 {
		t.Fatalf("%+v", f)
	}
	if f.Decider.Name() != "llm/capped" || f.Resolvers[0].Name() != "model" || f.Resolvers[1].Name() != "computer" || f.Escalation != "n/a" || f.ComputerUse != "llm" {
		t.Fatalf("%s %s %s %s", f.Decider.Name(), f.Resolvers[0].Name(), f.Escalation, f.ComputerUse)
	}
	if !strings.Contains(FallbackStatus(c), "provider llm, model gpt-6-luna, escalation n/a, computer use llm, at most $0.50 and 20 calls") {
		t.Fatal(FallbackStatus(c))
	}
	l := &recipe.Loaded{Recipe: recipe.Recipe{Game: recipe.Game{Title: "Genshin Impact", Language: "zh-CN"}, Avoid: []string{"补充树脂"},
		Entries: []recipe.Entry{{Name: "Heal", Description: "Heal at a statue"}}}}
	f.ForRecipe(l)
	if !strings.Contains(f.model.Rules, "Genshin Impact") || !strings.Contains(f.model.Rules, "- Heal: Heal at a statue") {
		t.Fatal(f.model.Rules)
	}
	if !strings.Contains(f.computer.Rules, "Never click or confirm anything labelled: 补充树脂") || !strings.Contains(f.computer.Rules, "call done") {
		t.Fatal(f.computer.Rules)
	}
	r := f.Record(context.Background())
	if r.Off != "" || r.Calls != 0 || r.ChargedUSD != 0 || r.MaxCalls != 20 {
		t.Fatalf("%+v", r)
	}
	c.DecisionProvider, c.DecisionModel = config.ProviderDecisions, "gpt-6-luna"
	if f = ModelFallback(context.Background(), c); f.Off != "" || f.Decider.Name() != "openai_decisions→llm/capped" {
		t.Fatalf("decisions: %+v", f)
	}
	// A Jev-like provider escalates to the LLM and keeps computer use: the
	// ledger opens for the LLM's share. With escalation none and computer
	// use off nothing is priced, so no ledger opens.
	c.DecisionProvider, c.DecisionModel, c.JevEndpoint = config.ProviderJev, "", "https://jev.example/decide"
	if f = ModelFallback(context.Background(), c); f.Off != "" || f.Decider.Name() != "jev→llm/capped" || f.guard == nil || f.Escalation != "llm" || f.Model != "jev-latest" {
		t.Fatalf("jev: %+v", f)
	}
	runner := NewRunner(maaext.Runtime{}, nil, true, nil, nil, f)
	if runner.Decider == nil || len(runner.Resolvers.Resolvers) != 2 || runner.Resolvers.Last == nil {
		t.Fatalf("runner %+v", runner)
	}
	c.Escalation, c.ComputerUse = "none", "off"
	if f = ModelFallback(context.Background(), c); f.Off != "" || f.Decider.Name() != "jev/capped" || f.guard != nil || len(f.Resolvers) != 1 || !strings.HasPrefix(f.Escalation, "off: ") || !strings.HasPrefix(f.ComputerUse, "off: ") {
		t.Fatalf("jev alone: %+v", f)
	}
	c.DecisionProvider, c.DecisionModel, c.Escalation, c.ComputerUse = config.ProviderClef, "clef-flash", "", ""
	c.APIKey = ""
	if f = ModelFallback(context.Background(), c); f.Off != "" || f.Decider.Name() != "clef/capped" || f.guard != nil || f.Escalation != "off: no API key (api_key, api_key_file or ALICELOOP_API_KEY)" || f.Model != "clef-flash" {
		t.Fatalf("clef without an LLM key: %+v", f)
	}
	if off := NewRunner(maaext.Runtime{}, nil, false, nil, nil, &Fallback{Off: "x"}); off.Decider != nil || len(off.Resolvers.Resolvers) != 0 {
		t.Fatalf("off runner %+v", off)
	}
}
