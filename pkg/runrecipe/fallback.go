package runrecipe

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/agentcli"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/operator"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

// Fallback is a run's bounded model use (design §8.6 and D4 as revised on
// 2026-10-30), in the order a question travels:
//
//  1. the decision provider (`decision_provider`) ranks AliceDecide's
//     eligible candidates and a blocker's recoveries: a Jev-like model
//     (jev, clef, openai_decisions) answers fast with a calibrated
//     distribution, the LLM through one function call;
//  2. a Jev-like provider escalates to the LLM (`escalation: llm`) when
//     it chose "escalate", answered below confidence, or failed;
//  3. on a blocker the recoveries did not clear, the LLM operates the
//     screen itself (`computer_use: on`): click, key, text, wheel, a
//     step per call, until done, give_up or the step cap.
//
// Everything shares one decider.Cap with the run's dollar and call caps
// (run_budget_usd, run_model_calls) on top of the ledger's ceiling
// (budget_usd). Off says why a run has no model at all; Escalation and
// ComputerUse say whether those stages are on, or why not.
type Fallback struct {
	Provider, Model string
	BudgetUSD       float64
	MaxCalls        int
	Off             string
	// Escalation is "llm", "n/a" (the LLM is the first decider) or
	// "off: why". ComputerUse is "llm" or "off: why".
	Escalation, ComputerUse string

	Decider   decider.Decider
	Resolvers []resolver.Resolver
	cap       *decider.Cap
	guard     *spend.Guard
	escalator *decider.Escalating
	model     *resolver.Model
	computer  *resolver.Computer
}

// ModelRecord is the fallback's use, in run.json.
type ModelRecord struct {
	Provider    string  `json:"provider,omitempty"`
	Model       string  `json:"model,omitempty"`
	Escalation  string  `json:"escalation,omitempty"`
	ComputerUse string  `json:"computer_use,omitempty"`
	BudgetUSD   float64 `json:"budget_usd,omitempty"`
	MaxCalls    int     `json:"max_calls,omitempty"`
	Calls       int     `json:"calls"`
	Refused     int     `json:"refused,omitempty"`
	Escalations int     `json:"escalations,omitempty"`
	ChargedUSD  float64 `json:"charged_usd,omitempty"`
	Off         string  `json:"off,omitempty"`
}

// llmOff says why the configured LLM (and the ledger that prices it)
// cannot serve a run, or "" when it can.
func llmOff(c config.Config, model string) string {
	if c.AgentProvider() {
		if _, err := agentcli.Locate(agentcli.Kind(c.LLMProviderName()), c.AgentPath); err != nil {
			return err.Error()
		}
		return ""
	}
	return apiOff(c, model)
}

// apiOff is llmOff for a request that goes to base_url with the API key
// whatever llm_provider says: the endpoint way, and OpenAI Decisions.
func apiOff(c config.Config, model string) string {
	switch {
	case c.APIKey == "":
		return "no API key (api_key, api_key_file or ALICELOOP_API_KEY)"
	case c.BudgetUSD <= 0:
		return "budget_usd is 0: the ledger has no ceiling"
	}
	if _, _, err := spend.Quote(model, origin(c.BaseURL), rates(c)); err != nil {
		return "the spend guard cannot price " + model + ": " + err.Error()
	}
	return ""
}

// planFallback reads what the configuration gives a run without opening
// the ledger: the provider, its model, the caps, the later stages, or
// why there is none.
func planFallback(c config.Config) Fallback {
	f := Fallback{Provider: c.Provider(), BudgetUSD: c.RunBudgetUSD, MaxCalls: c.RunModelCalls, Model: c.LLMModelName()}
	p, known := decider.Lookup(f.Provider)
	if f.Provider != config.ProviderLLM {
		f.Model = c.DecisionModelName()
	}
	llm := llmOff(c, c.Model)
	switch {
	case !known:
		f.Off = "unknown decision provider " + f.Provider
	case c.RunBudgetUSD <= 0:
		f.Off = "run_budget_usd is 0"
	case c.RunModelCalls <= 0:
		f.Off = "run_model_calls is 0"
	case p.Endpoint && c.JevEndpoint == "":
		f.Off = "jev_endpoint is not set"
	case f.Provider == config.ProviderLLM && llm != "":
		f.Off = llm
	case f.Provider == config.ProviderDecisions:
		if off := apiOff(c, f.Model); off != "" {
			f.Off = off
		}
	}
	if f.Off != "" {
		return f
	}
	switch {
	case f.Provider == config.ProviderLLM:
		f.Escalation = "n/a"
	case !c.EscalationOn():
		f.Escalation = "off: escalation none"
	case llm != "":
		f.Escalation = "off: " + llm
	default:
		f.Escalation = "llm"
	}
	switch {
	case !c.ComputerUseOn():
		f.ComputerUse = "off: computer_use off"
	case llm != "":
		f.ComputerUse = "off: " + llm
	default:
		f.ComputerUse = "llm"
	}
	return f
}

// FallbackStatus is one line for doctor and the run log.
func FallbackStatus(c config.Config) string {
	f := planFallback(c)
	if f.Off != "" {
		return "off: " + f.Off
	}
	return fmt.Sprintf("provider %s, model %s, escalation %s, computer use %s, at most $%.2f and %d calls per run", f.Provider, f.Model, f.Escalation, f.ComputerUse, f.BudgetUSD, f.MaxCalls)
}

func origin(base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return ""
	}
	return spend.Origin(u)
}

// rates is the configured price of the configured model at base_url's
// origin (as maabackend.Rates, which this package cannot import).
func rates(c config.Config) []spend.Rate {
	if !c.Pricing.Set() || origin(c.BaseURL) == "" {
		return nil
	}
	return []spend.Rate{{Model: c.Model, Origin: origin(c.BaseURL), InputUSDPerM: c.Pricing.InputUSDPerM, OutputUSDPerM: c.Pricing.OutputUSDPerM}}
}

// ModelFallback builds the run's fallback from the configuration, opening
// the spend ledger when a priced model takes part. A configuration that
// gives none, or a ledger that cannot open, yields a Fallback with Off
// set, never an error: the run then behaves as before 2026-10-30, with
// no model.
func ModelFallback(ctx context.Context, c config.Config) *Fallback {
	f := planFallback(c)
	if f.Off != "" {
		return &f
	}
	opts := decider.Options{BaseURL: c.BaseURL, APIKey: c.APIKey, Model: c.Model, API: c.LLMAPI, Effort: c.ReasoningEffort,
		Endpoint: c.JevEndpoint, EndpointKey: c.JevAPIKey, DecisionModel: c.DecisionModelName(), Images: c.DecisionImages,
		Timeout: max(c.DecisionTimeout(), 10*time.Second)}
	// A coding agent answers the LLM's turns; its decider and operator
	// get the agent's own timeout, and the ledger prices nothing.
	var agent *agentcli.Agent
	if c.AgentProvider() {
		a := agentcli.Agent{Kind: agentcli.Kind(c.LLMProviderName()), Path: c.AgentPath, Model: c.AgentModel, Effort: c.ReasoningEffort,
			Dir: filepath.Join(c.RuntimeDir, "agent"), Timeout: max(c.Timeout(), agentcli.DefaultTimeout)}
		agent, opts.Turner = &a, a
	}
	first, err := decider.Build(f.Provider, opts)
	if err != nil {
		f.Off = err.Error()
		return &f
	}
	opts.Timeout = c.Timeout()
	var llm decider.Decider
	if f.Escalation == "llm" || f.ComputerUse == "llm" {
		if llm, err = decider.Build(config.ProviderLLM, opts); err != nil {
			f.Off = err.Error()
			return &f
		}
	}
	f.cap = &decider.Cap{MaxCalls: f.MaxCalls, MaxUSD: f.BudgetUSD}
	p, _ := decider.Lookup(f.Provider)
	if agent == nil && (p.Priced || llm != nil) {
		path, err := c.SpendLedgerPath()
		if err == nil {
			f.guard, err = spend.Open(path, c.BudgetUSD, rates(c)...)
		}
		if err != nil {
			f.Off = "spend ledger: " + err.Error()
			return &f
		}
		start, err := f.guard.Snapshot(ctx)
		if err != nil {
			f.Off = "spend ledger: " + err.Error()
			return &f
		}
		f.cap.Guard = f.guard
		f.cap.Spent = func(ctx context.Context) (float64, error) {
			s, err := f.guard.Snapshot(ctx)
			return s.ChargedUSD - start.ChargedUSD, err
		}
	}
	inner := first
	if f.Escalation == "llm" {
		f.escalator = &decider.Escalating{First: first, Then: llm}
		inner = f.escalator
	}
	capped := &decider.Capped{Decider: inner, Cap: f.cap}
	// decision_images decides whether AliceDecide's question carries the
	// frame, for every provider. A blocker's recoveries keep theirs (D4).
	f.Decider = capped
	if !c.DecisionImages {
		f.Decider = decider.WithoutFrames(capped)
	}
	f.model = &resolver.Model{Decider: capped}
	f.Resolvers = []resolver.Resolver{f.model}
	if f.ComputerUse == "llm" {
		op := operator.LLM{BaseURL: c.BaseURL, APIKey: c.APIKey, Model: c.Model, API: c.LLMAPI, Effort: c.ReasoningEffort, Client: opts.Client(), Turner: opts.Turner}
		f.computer = &resolver.Computer{Operator: operator.Capped{Operator: op, Cap: f.cap}}
		f.Resolvers = append(f.Resolvers, f.computer)
	}
	return &f
}

// ForRecipe gives the resolvers the recipe's context: the game, the
// run's entries, what the recoveries are for, and the labels no input
// may target.
func (f *Fallback) ForRecipe(l *recipe.Loaded) {
	if f == nil || l == nil || f.Off != "" {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Game: %s (client language %s). The routine runs these entries in order:\n", l.Game.Title, l.Game.Language)
	for _, e := range l.Entries {
		fmt.Fprintf(&b, "- %s: %s\n", e.Name, e.Description)
	}
	if len(l.Avoid) > 0 {
		fmt.Fprintf(&b, "Never click or confirm anything labelled: %s.\n", strings.Join(l.Avoid, ", "))
	}
	if f.model != nil {
		f.model.Rules = b.String() + "It is stuck at the node in the state, on the screen shown. Each choice is a recovery the recipe can run; pick the one whose description matches what the screen shows, or none when the screen is a game state none of them addresses. A CAPTCHA requiring visual reasoning and input belongs to computer use: choose none unless a listed recovery actually solves it; refreshing the challenge is not solving it."
	}
	if f.computer != nil {
		f.computer.Rules = b.String() + "It is stuck at the node in the state, on the screen shown; the recoveries listed as tried did not change it. Clear what is in the way so the routine can continue from a screen it knows, then call done."
	}
}

// Record is the fallback's use so far.
func (f *Fallback) Record(ctx context.Context) *ModelRecord {
	if f == nil {
		return nil
	}
	r := &ModelRecord{Provider: f.Provider, Model: f.Model, Escalation: f.Escalation, ComputerUse: f.ComputerUse, BudgetUSD: f.BudgetUSD, MaxCalls: f.MaxCalls, Off: f.Off}
	if f.Off != "" {
		return r
	}
	r.Calls, r.Refused = f.cap.Use()
	if f.escalator != nil {
		r.Escalations = f.escalator.Escalations()
	}
	if f.cap.Spent != nil {
		if usd, err := f.cap.Spent(ctx); err == nil {
			r.ChargedUSD = usd
		}
	}
	return r
}

// String is the log line of a prepared run.
func (f *Fallback) String() string {
	if f == nil || f.Off != "" {
		off := "unconfigured"
		if f != nil {
			off = f.Off
		}
		return "model fallback off: " + off
	}
	return fmt.Sprintf("model fallback: provider %s, model %s, escalation %s, computer use %s, at most $%.2f and %d calls this run", f.Provider, f.Model, f.Escalation, f.ComputerUse, f.BudgetUSD, f.MaxCalls)
}

var errNoFallback = errors.New("no model fallback")
