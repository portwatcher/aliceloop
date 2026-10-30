package runrecipe

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

// Fallback is a run's bounded model use (design §8.6 and D4 as revised on
// 2026-10-30): the decider AliceDecide ranks with when two or more
// candidates are eligible, and the model-backed resolver that offers the
// recipe's recoveries on a blocker. Both share one decider.Capped with the
// run's dollar and call caps (run_budget_usd, run_model_calls) on top of
// the ledger's ceiling (budget_usd). Off says why a run has none.
type Fallback struct {
	Provider, Model string
	BudgetUSD       float64
	MaxCalls        int
	Off             string

	Decider  decider.Decider
	Resolver resolver.Resolver
	capped   *decider.Capped
	guard    *spend.Guard
	model    *resolver.Model
}

// ModelRecord is the fallback's use, in run.json.
type ModelRecord struct {
	Provider   string  `json:"provider,omitempty"`
	Model      string  `json:"model,omitempty"`
	BudgetUSD  float64 `json:"budget_usd,omitempty"`
	MaxCalls   int     `json:"max_calls,omitempty"`
	Calls      int     `json:"calls"`
	Refused    int     `json:"refused,omitempty"`
	ChargedUSD float64 `json:"charged_usd,omitempty"`
	Off        string  `json:"off,omitempty"`
}

// planFallback reads what the configuration gives a run without opening
// the ledger: the provider, its model, the caps, or why there is none.
func planFallback(c config.Config) Fallback {
	f := Fallback{Provider: c.Provider(), BudgetUSD: c.RunBudgetUSD, MaxCalls: c.RunModelCalls}
	switch f.Provider {
	case config.ProviderDecisions:
		f.Model = c.DecisionModel
	case config.ProviderJev:
		f.Model = "jev"
	default:
		f.Model = c.Model
	}
	switch {
	case c.RunBudgetUSD <= 0:
		f.Off = "run_budget_usd is 0"
	case c.RunModelCalls <= 0:
		f.Off = "run_model_calls is 0"
	case f.Provider == config.ProviderJev && c.JevEndpoint == "":
		f.Off = "jev_endpoint is not set"
	case f.Provider == config.ProviderJev:
		return f
	case c.APIKey == "":
		f.Off = "no API key (api_key, api_key_file or ALICELOOP_API_KEY)"
	case c.BudgetUSD <= 0:
		f.Off = "budget_usd is 0: the ledger has no ceiling"
	default:
		if _, _, err := spend.Quote(f.Model, origin(c.BaseURL), rates(c)); err != nil {
			f.Off = "the spend guard cannot price " + f.Model + ": " + err.Error()
		}
	}
	return f
}

// FallbackStatus is one line for doctor and the run log.
func FallbackStatus(c config.Config) string {
	f := planFallback(c)
	if f.Off != "" {
		return "off: " + f.Off
	}
	return fmt.Sprintf("provider %s, model %s, at most $%.2f and %d calls per run", f.Provider, f.Model, f.BudgetUSD, f.MaxCalls)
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
// the spend ledger. A configuration that gives none, or a ledger that
// cannot open, yields a Fallback with Off set, never an error: the run
// then behaves as before 2026-10-30, with no model.
func ModelFallback(ctx context.Context, c config.Config) *Fallback {
	f := planFallback(c)
	if f.Off != "" {
		return &f
	}
	var inner decider.Decider
	switch f.Provider {
	case config.ProviderDecisions:
		inner = decider.OpenAIDecisionsDecider{BaseURL: c.BaseURL, APIKey: c.APIKey, Model: c.DecisionModel, IncludeFrame: c.DecisionImages,
			Client: &http.Client{Timeout: max(c.DecisionTimeout(), 10*time.Second)}}
	case config.ProviderJev:
		inner = decider.JevCloudDecider{Endpoint: c.JevEndpoint, APIKey: c.JevAPIKey, Client: &http.Client{Timeout: max(c.DecisionTimeout(), 10*time.Second)}}
	default:
		inner = decider.LLMDecider{BaseURL: c.BaseURL, APIKey: c.APIKey, Model: c.Model, API: c.LLMAPI, Effort: c.ReasoningEffort, Client: &http.Client{Timeout: c.Timeout()}}
	}
	f.capped = &decider.Capped{Decider: inner, MaxCalls: f.MaxCalls, MaxUSD: f.BudgetUSD}
	if f.Provider != config.ProviderJev {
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
		f.capped.Guard = f.guard
		f.capped.Spent = func(ctx context.Context) (float64, error) {
			s, err := f.guard.Snapshot(ctx)
			return s.ChargedUSD - start.ChargedUSD, err
		}
	}
	f.Decider = f.capped
	f.model = &resolver.Model{Decider: f.capped}
	f.Resolver = f.model
	return &f
}

// ForRecipe gives the resolver the recipe's context: the game, the run's
// entries and what the recoveries are for.
func (f *Fallback) ForRecipe(l *recipe.Loaded) {
	if f == nil || f.model == nil || l == nil {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Game: %s (client language %s). The routine runs these entries in order:\n", l.Game.Title, l.Game.Language)
	for _, e := range l.Entries {
		fmt.Fprintf(&b, "- %s: %s\n", e.Name, e.Description)
	}
	b.WriteString("It is stuck at the node in the state, on the screen shown. Each choice is a recovery the recipe can run; pick the one whose description matches what the screen shows, or none when the screen is a game state none of them addresses.")
	f.model.Rules = b.String()
}

// Record is the fallback's use so far.
func (f *Fallback) Record(ctx context.Context) *ModelRecord {
	if f == nil {
		return nil
	}
	r := &ModelRecord{Provider: f.Provider, Model: f.Model, BudgetUSD: f.BudgetUSD, MaxCalls: f.MaxCalls, Off: f.Off}
	if f.Off != "" {
		return r
	}
	r.Calls, r.Refused = f.capped.Use()
	if f.capped.Spent != nil {
		if usd, err := f.capped.Spent(ctx); err == nil {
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
	return fmt.Sprintf("model fallback: provider %s, model %s, at most $%.2f and %d calls this run", f.Provider, f.Model, f.BudgetUSD, f.MaxCalls)
}

var errNoFallback = errors.New("no model fallback")
