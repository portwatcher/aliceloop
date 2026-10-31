package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/agentcli"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/harness/maabackend"
	"github.com/portwatcher/aliceloop/pkg/runrecipe"
	"github.com/portwatcher/aliceloop/pkg/spend"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

// The Settings page: the provider profiles `cook` and run's fallback use
// (settings_profiles.go) and the settings beside them, read and written in
// ~/.aliceloop/config.yaml, each value with its source. An API key is
// write-only: no response carries it.

func (s *Server) settingsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings", handle(func(http.ResponseWriter, *http.Request) (any, error) { return s.settings(), nil }))
	mux.HandleFunc("PUT /api/settings", handle(s.putSettings))
	mux.HandleFunc("POST /api/settings/test", handle(s.testConnection))
	mux.HandleFunc("GET /api/settings/agents", handle(s.agents))
	s.profileRoutes(mux)
}

func (s *Server) configPath() string { return filepath.Join(s.Home, "config.yaml") }

// loadConfig re-reads the configuration, so a cook uses what the Settings
// page saved, not the console's startup snapshot.
func (s *Server) loadConfig() (config.Config, config.Sources, error) {
	if s.LoadConfig != nil {
		return s.LoadConfig()
	}
	return config.LoadPathWith(s.configPath(), config.Options{KeysDir: s.keysDir()})
}

// settingsKeys are the settings the page shows, in its order: those of the
// profile in use, with the environment's overrides, then the global ones.
var settingsKeys = []string{"llm_provider", "agent_path", "agent_model", "base_url", "llm_api", "model", "reasoning_effort", "api_key", "api_key_file", "budget_usd", "pricing.input_usd_per_m", "pricing.output_usd_per_m",
	"decision_provider", "escalation", "computer_use", "run_budget_usd", "run_model_calls"}

type settingField struct {
	Value  any           `json:"value,omitempty"`
	Set    *bool         `json:"set,omitempty"`
	Source config.Source `json:"source"`
	Env    string        `json:"env"`
	// Via is api_key_file when the effective key was read from that file.
	Via string `json:"via,omitempty"`
}

type settingsView struct {
	Path string `json:"path"`
	// Profiles are the provider profiles; Active names the one in use and
	// ActiveSource what chose it; FileActive is config.yaml's active, which
	// cannot be deleted. Listed is false while config.yaml has no
	// providers list (its flat keys are the profile default).
	Profiles     []profileView           `json:"profiles"`
	Active       string                  `json:"active"`
	FileActive   string                  `json:"file_active"`
	ActiveSource config.Source           `json:"active_source"`
	Listed       bool                    `json:"listed"`
	KeysDir      string                  `json:"keys_dir"`
	Precedence   []config.Source         `json:"precedence"`
	Fields       map[string]settingField `json:"fields"`
	// Price is what the spend guard reserves per million tokens, margin
	// included; PriceError why it refuses the configured model.
	Price      *priceView `json:"price,omitempty"`
	PriceError string     `json:"price_error,omitempty"`
	// Agent is the configured coding agent's status (llm_provider
	// claude_code or codex): the CLI found, its version, its login. Such
	// a provider is unmetered: the ledger prices none of its turns.
	Agent     *agentcli.Status `json:"agent,omitempty"`
	Unmetered bool             `json:"unmetered,omitempty"`
	// Fallback is runrecipe.FallbackStatus: what a run's model fallback
	// would use, or why it is off.
	Fallback string `json:"fallback,omitempty"`
	Error    string `json:"error,omitempty"`
}

type priceView struct {
	InputUSDPerM  float64 `json:"input_usd_per_m"`
	OutputUSDPerM float64 `json:"output_usd_per_m"`
	Builtin       bool    `json:"builtin"`
}

func (s *Server) settings() settingsView {
	c, src, err := s.loadConfig()
	v := settingsView{Path: s.configPath(), Precedence: []config.Source{config.SourceFlag, config.SourceEnv, config.SourceFile, config.SourceDefault}, Fields: map[string]settingField{}}
	if err != nil {
		v.Error = err.Error()
	}
	v.Active, v.ActiveSource, v.Listed, v.KeysDir = c.Profile, src.Of("active"), len(c.Providers) > 0, s.keysDir()
	file, _ := os.ReadFile(s.configPath())
	list, fileActive, _, ferr := config.FileProfiles(file)
	v.FileActive = fileActive
	switch {
	case err == nil:
		v.Profiles = s.profileViews(c)
	case ferr == nil:
		// The profile in use does not load; the list still offers the
		// others, to fix it or to activate another.
		v.Profiles = s.profileViews(config.Config{Providers: list})
	}
	values := map[string]any{"llm_provider": c.LLMProvider, "agent_path": c.AgentPath, "agent_model": c.AgentModel,
		"base_url": c.BaseURL, "llm_api": c.LLMAPI, "model": c.Model, "reasoning_effort": c.ReasoningEffort,
		"api_key_file": c.APIKeyFile, "budget_usd": c.BudgetUSD,
		"pricing.input_usd_per_m": c.Pricing.InputUSDPerM, "pricing.output_usd_per_m": c.Pricing.OutputUSDPerM,
		"decision_provider": c.DecisionProvider, "escalation": c.Escalation, "computer_use": c.ComputerUse, "run_budget_usd": c.RunBudgetUSD, "run_model_calls": float64(c.RunModelCalls)}
	for _, key := range settingsKeys {
		f := settingField{Value: values[key], Source: src.Of(key), Env: config.EnvVar(key)}
		if key == "api_key" {
			set := c.APIKey != ""
			f.Set = &set
			if via, ok := src[config.KeyFromFile]; ok {
				f.Source, f.Via = via, "api_key_file"
			}
		}
		v.Fields[key] = f
	}
	if err == nil {
		v.Fallback = runrecipe.FallbackStatus(c)
		if c.AgentProvider() {
			st := s.detectAgent(agentcli.Kind(c.LLMProviderName()), c.AgentPath)
			v.Agent, v.Unmetered = &st, true
		} else if in, out, perr := maabackend.Quote(c); perr != nil {
			v.PriceError = perr.Error()
		} else {
			v.Price = &priceView{InputUSDPerM: in, OutputUSDPerM: out, Builtin: spend.Builtin(c.Model) && !c.Pricing.Set()}
		}
	}
	return v
}

// settingsRequest is PUT /api/settings: the settings beside the profiles.
// An absent field is unchanged; an empty string or a zero removes the key
// from the file, so its default applies.
type settingsRequest struct {
	BudgetUSD *float64 `json:"budget_usd"`
	// DecisionProvider, RunBudgetUSD and RunModelCalls are the run's model
	// fallback; a zero cap turns it off, which the file records as 0.
	DecisionProvider *string  `json:"decision_provider"`
	Escalation       *string  `json:"escalation"`
	ComputerUse      *string  `json:"computer_use"`
	RunBudgetUSD     *float64 `json:"run_budget_usd"`
	RunModelCalls    *float64 `json:"run_model_calls"`
	// UpdateCheck is update_check, which the Settings page's update
	// section shows (GET /api/update).
	UpdateCheck *string `json:"update_check"`
}

// changes lists the request's edits; a key the environment overrides is
// refused, since saving it would change nothing the user can see.
func (req settingsRequest) changes(env func(string) (string, bool)) ([]config.Change, error) {
	var out []config.Change
	add := func(key string, value any, remove bool) error {
		if name := config.EnvVar(key); name != "" {
			if _, ok := env(name); ok {
				return failf(http.StatusConflict, name+" is set in the environment and overrides "+key+"; change or unset it there")
			}
		}
		if remove {
			value = nil
		}
		out = append(out, config.Change{Key: key, Value: value})
		return nil
	}
	text := func(key string, p *string) error {
		if p == nil {
			return nil
		}
		v := strings.TrimSpace(*p)
		return add(key, v, v == "")
	}
	number := func(key string, p *float64) error {
		if p == nil {
			return nil
		}
		return add(key, *p, *p == 0)
	}
	// A run cap of 0 is kept in the file: it is the way to turn the
	// fallback off, while the default is on.
	kept := func(key string, p *float64) error {
		if p == nil {
			return nil
		}
		return add(key, *p, false)
	}
	errs := []error{number("budget_usd", req.BudgetUSD),
		text("decision_provider", req.DecisionProvider), text("escalation", req.Escalation), text("computer_use", req.ComputerUse),
		kept("run_budget_usd", req.RunBudgetUSD), kept("run_model_calls", req.RunModelCalls), text("update_check", req.UpdateCheck)}
	return out, errors.Join(errs...)
}

// putSettings edits config.yaml, keeping its other keys, and saves it only
// when the result passes config.Load's rules with the current environment.
func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) (any, error) {
	var req settingsRequest
	if err := readJSON(w, r, &req); err != nil {
		return nil, err
	}
	changes, err := req.changes(os.LookupEnv)
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) {
			return nil, &apiError{status: ae.status, msg: err.Error()}
		}
		return nil, err
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	path := s.configPath()
	old, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	next, err := config.Apply(old, changes)
	if err != nil {
		return nil, failf(http.StatusBadRequest, "config.yaml: "+err.Error())
	}
	if _, _, err := config.Parse(next, os.LookupEnv); err != nil {
		return nil, failf(http.StatusBadRequest, err.Error())
	}
	if err := config.WriteFile(path, next); err != nil {
		return nil, err
	}
	return s.settings(), nil
}

// connectionTestBudgetUSD is the cumulative ceiling of the connection
// tests' own ledger, ~/.aliceloop/connection-test-spend.json.
const connectionTestBudgetUSD = 1

// testConnection sends one minimal request through the normal transport
// and spend guard: the profile's model (the one in use unless the body
// names another) with one strict function tool, as a cook's turn has, so
// an endpoint that cannot serve a cook fails here.
func (s *Server) testConnection(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Profile string `json:"profile"`
	}
	if err := readJSON(w, r, &req); err != nil {
		return nil, err
	}
	c, _, err := s.loadConfigFor(req.Profile)
	if err != nil {
		return nil, failf(http.StatusBadRequest, err.Error())
	}
	model, err := maabackend.Model(c)
	if err != nil {
		s.recordTest(c.Profile, err)
		return nil, failf(http.StatusBadRequest, err.Error())
	}
	guard, err := spend.Open(filepath.Join(s.Home, "connection-test-spend.json"), connectionTestBudgetUSD, maabackend.Rates(c)...)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(transport.WithSpendGuard(r.Context(), guard), c.Timeout())
	defer cancel()
	reply, err := model.Turn(ctx, transport.TurnRequest{
		System:          "This is a connection test. Answer in one short sentence.",
		Messages:        []transport.TurnMessage{{Role: "user", Text: "Reply with OK and your model name. Do not call the tool."}},
		Tools:           []transport.FunctionTool{{Name: "noop", Description: "Does nothing; part of the connection test.", Parameters: json.RawMessage(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`)}},
		MaxOutputTokens: 512,
	})
	s.recordTest(c.Profile, err)
	out := map[string]any{"profile": c.Profile, "provider": c.LLMProviderName(), "model": model.Name(), "base_url": c.BaseURL, "llm_api": c.LLMAPI}
	if c.AgentProvider() {
		out["base_url"] = ""
	}
	if snap, serr := guard.Snapshot(context.Background()); serr == nil {
		out["ledger"] = snap
	}
	if err != nil {
		out["error"] = err.Error()
		return nil, &apiError{status: http.StatusBadGateway, msg: err.Error(), extra: out}
	}
	out["reply"], out["usage"] = reply.Text, reply.Usage
	if len(reply.Calls) > 0 {
		out["called"] = reply.Calls[0].Name
	}
	return out, nil
}

// agentStatusTTL is how long a detected agent's status is reused: the
// check starts the CLI for its version, which costs a second or two.
const agentStatusTTL = 30 * time.Second

type agentStatus struct {
	at time.Time
	st agentcli.Status
}

// detectAgent is agentcli.Detect with a short cache per agent and path.
func (s *Server) detectAgent(kind agentcli.Kind, path string) agentcli.Status {
	key := string(kind) + "\x00" + path
	s.agentMu.Lock()
	if cached, ok := s.agentStatus[key]; ok && time.Since(cached.at) < agentStatusTTL {
		s.agentMu.Unlock()
		return cached.st
	}
	s.agentMu.Unlock()
	st := agentcli.Detect(s.ctx, kind, path)
	s.agentMu.Lock()
	if s.agentStatus == nil {
		s.agentStatus = map[string]agentStatus{}
	}
	s.agentStatus[key] = agentStatus{at: time.Now(), st: st}
	s.agentMu.Unlock()
	return st
}

// agents is GET /api/settings/agents: every supported coding agent's
// status, for the page's chooser; agent_path applies to the configured
// one only.
func (s *Server) agents(http.ResponseWriter, *http.Request) (any, error) {
	c, _, _ := s.loadConfig()
	out := map[string]agentcli.Status{}
	for _, kind := range agentcli.Kinds {
		path := ""
		if string(kind) == c.LLMProviderName() {
			path = c.AgentPath
		}
		out[string(kind)] = s.detectAgent(kind, path)
	}
	return out, nil
}
