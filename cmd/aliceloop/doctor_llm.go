package main

import (
	"context"
	"fmt"
	"io"

	"github.com/portwatcher/aliceloop/pkg/agentcli"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/harness/maabackend"
	"github.com/portwatcher/aliceloop/pkg/planner"
	"github.com/portwatcher/aliceloop/pkg/runrecipe"
)

// doctorLLM prints the effective endpoint `aliceloop build` would use, each
// value with its source (env, file or default), and whether the spend guard
// can price the model. It never prints a credential or calls the API.
func doctorLLM(w io.Writer, c config.Config, src config.Sources) {
	if c.AgentProvider() {
		doctorAgent(w, c, src)
		return
	}
	api := c.LLMAPI
	if api == "" {
		api = "chat_completions"
	}
	effort := c.ReasoningEffort
	if effort == "" {
		effort = "(unset)"
	}
	fmt.Fprintf(w, "LLM\tINFO\tmodel %s (%s); base_url %s (%s); llm_api %s (%s); reasoning_effort %s (%s); build and run's fallback call it\n",
		c.Model, src.Of("model"), c.BaseURL, src.Of("base_url"), api, src.Of("llm_api"), effort, src.Of("reasoning_effort"))
	key := "Not set: api_key, api_key_file or ALICELOOP_API_KEY"
	switch {
	case c.APIKey == "":
	case src[config.KeyFromFile] != "":
		key = fmt.Sprintf("Set from api_key_file %s (%s); hidden", c.APIKeyFile, src[config.KeyFromFile])
	default:
		key = fmt.Sprintf("Set (%s); hidden", src.Of("api_key"))
	}
	fmt.Fprintf(w, "API key\tINFO\t%s\n", key)
	if in, out, err := maabackend.Quote(c); err != nil {
		fmt.Fprintf(w, "Pricing\tREFUSED\t%v\n", err)
	} else {
		how := "built-in table"
		if c.Pricing.Set() {
			how = fmt.Sprintf("pricing %.4g/%.4g (%s/%s)", c.Pricing.InputUSDPerM, c.Pricing.OutputUSDPerM, src.Of("pricing.input_usd_per_m"), src.Of("pricing.output_usd_per_m"))
		}
		fmt.Fprintf(w, "Pricing\tOK\tguard reserves $%.4g input, $%.4g output per 1M tokens (%s, +10%%)\n", in, out, how)
	}
	if c.PlannerWebSearch {
		fmt.Fprintf(w, "Web search\tINFO\ton, at most %d searches per request\n", planner.MaxWebSearchCalls)
	}
	if c.BudgetUSD > 0 {
		fmt.Fprintf(w, "API budget\tINFO\tUSD %.2f (%s): the default of build --budget-usd and the ledger's ceiling\n", c.BudgetUSD, src.Of("budget_usd"))
	}
	fmt.Fprintf(w, "Run fallback\tINFO\t%s (run_budget_usd %s, run_model_calls %s, decision_provider %s)\n", runrecipe.FallbackStatus(c),
		src.Of("run_budget_usd"), src.Of("run_model_calls"), src.Of("decision_provider"))
}

// doctorAgent is the report for a coding agent as the model: the CLI,
// its version and login, the model asked for, and that nothing is priced.
func doctorAgent(w io.Writer, c config.Config, src config.Sources) {
	kind := agentcli.Kind(c.LLMProviderName())
	st := agentcli.Detect(context.Background(), kind, c.AgentPath)
	model := c.AgentModel
	if model == "" {
		model = "the agent's default"
	}
	effort := c.ReasoningEffort
	if effort == "" {
		effort = "(unset)"
	}
	fmt.Fprintf(w, "LLM\tINFO\tllm_provider %s (%s): the local coding agent's subscription; model %s (%s); reasoning_effort %s (%s); build and run's fallback run it through its CLI\n",
		kind, src.Of("llm_provider"), model, src.Of("agent_model"), effort, src.Of("reasoning_effort"))
	switch {
	case st.Error != "":
		fmt.Fprintf(w, "Agent CLI\tMISSING\t%s (agent_path %s)\n", st.Error, src.Of("agent_path"))
	default:
		fmt.Fprintf(w, "Agent CLI\tOK\t%s, version %s (agent_path %s); login on disk: %s\n", st.Path, st.Version, src.Of("agent_path"), st.SignedIn)
	}
	fmt.Fprintf(w, "Pricing\tINFO\tunmetered: the agent's plan is the cost; the ledger prices none of its turns, the tool-call, call and time caps still bound them\n")
	fmt.Fprintf(w, "Run fallback\tINFO\t%s (run_budget_usd %s, run_model_calls %s, decision_provider %s)\n", runrecipe.FallbackStatus(c),
		src.Of("run_budget_usd"), src.Of("run_model_calls"), src.Of("decision_provider"))
}
