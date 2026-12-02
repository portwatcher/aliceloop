package decider

import (
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/portwatcher/aliceloop/pkg/transport"
)

// Options is what a provider needs to build its decider: the configured
// LLM endpoint (BaseURL, APIKey, Model, API, Effort), the decision
// endpoint of a Jev-compatible service (Endpoint, EndpointKey), the
// decision model where the provider has one, and whether the frame is
// sent. The timeout and usage sink apply to every provider.
type Options struct {
	BaseURL, APIKey, Model, API, Effort  string
	Endpoint, EndpointKey, DecisionModel string
	Images                               bool
	Timeout                              time.Duration
	OnUsage                              func(transport.Usage)
	// Turner, when set, answers the LLM's requests in place of the HTTP
	// endpoint: a coding agent's subscription (pkg/agentcli).
	Turner transport.Turner
}

// Client is an HTTP client with the options' timeout (30 s when unset).
func (o Options) Client() *http.Client {
	if o.Timeout <= 0 {
		o.Timeout = 30 * time.Second
	}
	return &http.Client{Timeout: o.Timeout}
}

// Provider is one way to ask a model for a choice, with what a caller
// must know to use it well: whether it takes the frame, whether the spend
// ledger prices its requests (otherwise only the run's call cap bounds
// it), and whether its answer is a calibrated distribution (a decision
// model) or one chosen ID (a chat model through a function call). New
// builds the decider from the options; it fails on a missing endpoint or
// model, never on a missing key (the request then fails, and is counted).
type Provider struct {
	Name, Summary string
	Images        bool
	Priced        bool
	Probabilities bool
	// DefaultModel is the decision model used when none is configured.
	DefaultModel string
	// Endpoint says the provider posts to Options.Endpoint, a URL the
	// configuration must give (jev_endpoint).
	Endpoint bool
	New      func(Options) (Decider, error)
}

// Provider names, as decision_provider takes them.
const (
	ProviderLLM       = "llm"
	ProviderDecisions = "openai_decisions"
	ProviderJev       = "jev"
	ProviderClef      = "clef"
)

var providers = map[string]Provider{
	ProviderLLM: {Name: ProviderLLM, Summary: "the configured model through one strict choose call, with the frame", Images: true, Priced: true,
		New: func(o Options) (Decider, error) {
			if o.Turner == nil && (o.Model == "" || o.BaseURL == "") {
				return nil, fmt.Errorf("llm needs model and base_url")
			}
			return LLMDecider{BaseURL: o.BaseURL, APIKey: o.APIKey, Model: o.Model, API: o.API, Effort: o.Effort, Client: o.Client(), OnUsage: o.OnUsage, Turner: o.Turner}, nil
		}},
	ProviderDecisions: {Name: ProviderDecisions, Summary: "OpenAI Decisions (gpt-6-luna) at base_url, one choice question", Images: true, Priced: true, Probabilities: true, DefaultModel: "gpt-6-luna",
		New: func(o Options) (Decider, error) {
			if o.BaseURL == "" {
				return nil, fmt.Errorf("openai_decisions needs base_url")
			}
			return OpenAIDecisionsDecider{BaseURL: o.BaseURL, APIKey: o.APIKey, Model: o.DecisionModel, IncludeFrame: o.Images, Client: o.Client(), OnUsage: o.OnUsage}, nil
		}},
	ProviderJev: {Name: ProviderJev, Summary: "TypeSafe Jev (or a Jev-compatible service, OpenRouter's Decisions endpoint included) at jev_endpoint", Images: true, Probabilities: true, DefaultModel: "jev-latest", Endpoint: true,
		New: func(o Options) (Decider, error) {
			if o.Endpoint == "" {
				return nil, fmt.Errorf("jev needs jev_endpoint")
			}
			return SystemOneDecider{Endpoint: o.Endpoint, APIKey: o.EndpointKey, Model: o.DecisionModel, Dialect: DialectFor(o.Endpoint), IncludeFrame: o.Images, Client: o.Client(), OnUsage: o.OnUsage}, nil
		}},
	ProviderClef: {Name: ProviderClef, Summary: "Cloudflare Clef on Workers AI at jev_endpoint (Jev wire format, images as an array)", Images: true, Probabilities: true, DefaultModel: "clef", Endpoint: true,
		New: func(o Options) (Decider, error) {
			if o.Endpoint == "" {
				return nil, fmt.Errorf("clef needs jev_endpoint (the account's ai/run URL for @cf/cloudflare/clef)")
			}
			return SystemOneDecider{Endpoint: o.Endpoint, APIKey: o.EndpointKey, Model: o.DecisionModel, Dialect: DialectClef, IncludeFrame: o.Images, Client: o.Client(), OnUsage: o.OnUsage}, nil
		}},
}

// Lookup is the provider of that name.
func Lookup(name string) (Provider, bool) {
	p, ok := providers[name]
	return p, ok
}

// Names lists the providers, sorted.
func Names() []string {
	out := make([]string, 0, len(providers))
	for n := range providers {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Build is the provider's decider with its default model applied.
func Build(name string, o Options) (Decider, error) {
	p, ok := Lookup(name)
	if !ok {
		return nil, fmt.Errorf("unknown decision provider %q", name)
	}
	if o.DecisionModel == "" {
		o.DecisionModel = p.DefaultModel
	}
	return p.New(o)
}
