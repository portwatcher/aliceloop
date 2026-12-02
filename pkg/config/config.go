package config

import (
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/portwatcher/aliceloop/pkg/stopkey"
)

type Config struct {
	// Providers are named profiles of the model settings below and Active
	// the one in use (profiles.go); without a list, the flat keys form the
	// one profile "default". Profile names the profile Parse selected.
	Providers []Profile `yaml:"providers"`
	Active    string    `yaml:"active"`
	Profile   string    `yaml:"-"`
	// LLMProvider is how build and run's fallback reach a model: "api"
	// (the default: base_url, the key and the price below), "claude_code"
	// or "codex" (the local coding agent's CLI and its subscription;
	// pkg/agentcli). AgentPath names the CLI when it is not on PATH;
	// AgentModel the model it is asked for ("" is the agent's default).
	LLMProvider       string  `yaml:"llm_provider"`
	AgentPath         string  `yaml:"agent_path"`
	AgentModel        string  `yaml:"agent_model"`
	APIKey            string  `yaml:"api_key"`
	APIKeyFile        string  `yaml:"api_key_file"`
	BaseURL           string  `yaml:"base_url"`
	Model             string  `yaml:"model"`
	LLMAPI            string  `yaml:"llm_api"`
	ReasoningEffort   string  `yaml:"reasoning_effort"`
	Pricing           Pricing `yaml:"pricing"`
	PlannerWebSearch  bool    `yaml:"planner_web_search"`
	DecisionProvider  string  `yaml:"decision_provider"`
	DecisionModel     string  `yaml:"decision_model"`
	DecisionImages    bool    `yaml:"decision_images"`
	DecisionTimeoutMS int     `yaml:"decision_timeout_ms"`
	JevEndpoint       string  `yaml:"jev_endpoint"`
	JevAPIKey         string  `yaml:"jev_api_key"`
	MAALibPath        string  `yaml:"maa_lib_path"`
	MAAResourcePath   string  `yaml:"maa_resource_path"`
	ADBPath           string  `yaml:"adb_path"`
	RuntimeDir        string  `yaml:"runtime_dir"`
	TimeoutSeconds    int     `yaml:"timeout_seconds"`
	BudgetUSD         float64 `yaml:"budget_usd"`
	SpendLedger       string  `yaml:"spend_ledger"`
	// RunBudgetUSD caps what one `run` may charge for its model fallback
	// (AliceDecide and the model-backed resolver); 0 turns the fallback
	// off. RunModelCalls caps its calls. budget_usd remains the ledger's
	// ceiling over every process.
	RunBudgetUSD  float64 `yaml:"run_budget_usd"`
	RunModelCalls int     `yaml:"run_model_calls"`
	// Escalation says what a Jev-like decision_provider hands a question
	// to when it cannot settle it: "llm" (the configured model, the
	// default) or "none". ComputerUse lets the configured model drive the
	// screen itself on a blocker the recipe's recoveries did not clear:
	// "on" (the default) or "off". Both ride under the run caps.
	Escalation  string `yaml:"escalation"`
	ComputerUse string `yaml:"computer_use"`
	// UpdateCheck lets the console look for a newer release on GitHub as
	// it starts and twice a day: "on" (the default) or "off". Installing
	// one is always the person's click (pkg/update).
	UpdateCheck string `yaml:"update_check"`
	// ModelPython is the Python interpreter of the local model services:
	// a virtual environment the person installed, with PyTorch, LightGlue
	// and pycolmap for localization (pkg/map3d), and numpy and onnxruntime
	// for detection (pkg/sight). Empty: the services are not available.
	ModelPython string `yaml:"model_python"`
	// StopHotkey is the system-wide key that stops a run on Windows
	// (pkg/stopkey): "Pause" by default, a chord such as "Ctrl+Alt+End",
	// or "off".
	StopHotkey string `yaml:"stop_hotkey"`
}

// LLM providers (llm_provider): the manual endpoint, or a coding agent's
// subscription through its CLI.
const (
	LLMProviderAPI        = "api"
	LLMProviderClaudeCode = "claude_code"
	LLMProviderCodex      = "codex"
)

// LLMProviders lists llm_provider's values.
var LLMProviders = []string{LLMProviderAPI, LLMProviderClaudeCode, LLMProviderCodex}

// LLMProviderName is the effective llm_provider ("" is LLMProviderAPI).
func (c Config) LLMProviderName() string {
	if c.LLMProvider == "" {
		return LLMProviderAPI
	}
	return c.LLMProvider
}

// AgentProvider reports whether a coding agent's CLI serves as the LLM:
// no key, endpoint or price is needed, and the spend ledger prices
// nothing, since the subscription is billed by the agent's own plan.
func (c Config) AgentProvider() bool { return c.LLMProviderName() != LLMProviderAPI }

// LLMModelName is the model build and run name: the configured model at
// the endpoint, or the agent and the model it is asked for.
func (c Config) LLMModelName() string {
	if !c.AgentProvider() {
		return c.Model
	}
	if c.AgentModel == "" {
		return c.LLMProviderName() + " (its default model)"
	}
	return c.LLMProviderName() + "/" + c.AgentModel
}

// Decision providers: the configured chat model (the default), OpenAI's
// Decisions endpoint, TypeSafe Jev, or Cloudflare Clef (pkg/decider
// builds them; the Jev-compatible ones post to jev_endpoint).
const (
	ProviderLLM       = "llm"
	ProviderDecisions = "openai_decisions"
	ProviderJev       = "jev"
	ProviderClef      = "clef"
)

// Providers lists decision_provider's values.
var Providers = []string{ProviderLLM, ProviderDecisions, ProviderJev, ProviderClef}

// Provider is the effective decision_provider ("" is ProviderLLM).
func (c Config) Provider() string {
	if c.DecisionProvider == "" {
		return ProviderLLM
	}
	return c.DecisionProvider
}

// JevLike reports whether the provider posts to jev_endpoint.
func (c Config) JevLike() bool { return c.Provider() == ProviderJev || c.Provider() == ProviderClef }

// DecisionModelName is the decision model the provider uses: decision_model
// when set, else the provider's own default (gpt-6-luna, jev-latest, clef).
func (c Config) DecisionModelName() string {
	if c.DecisionModel != "" {
		return c.DecisionModel
	}
	return map[string]string{ProviderDecisions: "gpt-6-luna", ProviderJev: "jev-latest", ProviderClef: "clef"}[c.Provider()]
}

// EscalationOn reports whether a Jev-like provider escalates to the LLM.
func (c Config) EscalationOn() bool { return c.Escalation != "none" }

// ComputerUseOn reports whether the LLM may operate the screen on a blocker.
func (c Config) ComputerUseOn() bool { return c.ComputerUse != "off" }

// UpdateCheckOn reports whether the console checks for updates by itself.
func (c Config) UpdateCheckOn() bool { return c.UpdateCheck != "off" }

// Pricing is the operator's price for the configured model, in US dollars
// per million tokens. Zero means unset; a model without a built-in price
// needs both (docs/openai.md).
type Pricing struct {
	InputUSDPerM  float64 `yaml:"input_usd_per_m" json:"input_usd_per_m"`
	OutputUSDPerM float64 `yaml:"output_usd_per_m" json:"output_usd_per_m"`
}

// Set reports whether both prices are configured.
func (p Pricing) Set() bool { return p.InputUSDPerM > 0 && p.OutputUSDPerM > 0 }

// MaxPriceUSDPerM bounds a configured price, so a slip in the unit cannot
// pass unnoticed as an absurd rate.
const MaxPriceUSDPerM = 10000

func HomeDir() string {
	h, e := os.UserHomeDir()
	if e != nil {
		return ".aliceloop"
	}
	return filepath.Join(h, ".aliceloop")
}

// Path is the configuration file, ~/.aliceloop/config.yaml.
func Path() string { return filepath.Join(HomeDir(), "config.yaml") }

// Load reads ~/.aliceloop/config.yaml and the ALICELOOP_* environment.
func Load() (Config, error) {
	c, _, err := LoadPath(Path())
	return c, err
}

// LoadPath reads the configuration file at path (a missing file is empty)
// and the process environment, and reports each setting's source.
func LoadPath(path string) (Config, Sources, error) { return LoadPathWith(path, Options{}) }

// LoadPathWith is LoadPath with options; the managed key files default to
// the keys directory beside path.
func LoadPathWith(path string, o Options) (Config, Sources, error) {
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return Config{}, Sources{}, err
	}
	if o.KeysDir == "" {
		o.KeysDir = filepath.Join(filepath.Dir(path), "keys")
	}
	return ParseWith(b, os.LookupEnv, o)
}

// Parse is ParseWith without options.
func Parse(file []byte, env func(string) (string, bool)) (Config, Sources, error) {
	return ParseWith(file, env, Options{})
}

// ParseWith applies the precedence environment > file > default to the
// file's content and env (os.LookupEnv outside tests), validates the result
// and records where every effective value came from. A command flag sits
// above the environment; the command that has one marks its key SourceFlag.
// The profile in use is chosen first (profiles.go): its fields count as
// the file's, so the environment overrides them.
func ParseWith(file []byte, env func(string) (string, bool), o Options) (Config, Sources, error) {
	if o.KeysDir == "" {
		o.KeysDir = KeysDir()
	}
	c := Config{BaseURL: "https://api.openai.com/v1", Model: "gpt-4o-mini", DecisionImages: true, DecisionTimeoutMS: 5000, ADBPath: "adb", RuntimeDir: filepath.Join(HomeDir(), "runtime"), TimeoutSeconds: 30, SpendLedger: "~/.aliceloop/spend.json",
		RunBudgetUSD: 0.5, RunModelCalls: 20}
	src := Sources{}
	if len(file) > 0 {
		if e := yaml.Unmarshal(file, &c); e != nil {
			return c, src, e
		}
		if e := src.markFile(file); e != nil {
			return c, src, e
		}
	}
	if err := c.selectProfile(file, src, env, o); err != nil {
		return c, src, err
	}
	for key, p := range map[string]*string{"llm_provider": &c.LLMProvider, "agent_path": &c.AgentPath, "agent_model": &c.AgentModel, "api_key": &c.APIKey, "api_key_file": &c.APIKeyFile, "base_url": &c.BaseURL, "model": &c.Model, "llm_api": &c.LLMAPI, "reasoning_effort": &c.ReasoningEffort, "decision_provider": &c.DecisionProvider, "decision_model": &c.DecisionModel, "escalation": &c.Escalation, "computer_use": &c.ComputerUse, "update_check": &c.UpdateCheck, "stop_hotkey": &c.StopHotkey, "model_python": &c.ModelPython, "jev_endpoint": &c.JevEndpoint, "jev_api_key": &c.JevAPIKey, "maa_lib_path": &c.MAALibPath, "maa_resource_path": &c.MAAResourcePath, "adb_path": &c.ADBPath, "runtime_dir": &c.RuntimeDir, "spend_ledger": &c.SpendLedger} {
		if v, ok := env(EnvVar(key)); ok {
			*p, src[key] = v, SourceEnv
		}
	}
	for key, p := range map[string]*float64{"budget_usd": &c.BudgetUSD, "run_budget_usd": &c.RunBudgetUSD, "pricing.input_usd_per_m": &c.Pricing.InputUSDPerM, "pricing.output_usd_per_m": &c.Pricing.OutputUSDPerM} {
		if v, ok := env(EnvVar(key)); ok {
			n, e := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if e != nil {
				return c, src, fmt.Errorf("%s must be a finite nonnegative number", key)
			}
			*p, src[key] = n, SourceEnv
		}
	}
	for key, v := range map[string]float64{"budget_usd": c.BudgetUSD, "run_budget_usd": c.RunBudgetUSD} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return c, src, fmt.Errorf("%s must be a finite nonnegative number", key)
		}
	}
	if value, ok := env(EnvVar("run_model_calls")); ok {
		var e error
		if c.RunModelCalls, e = strconv.Atoi(value); e != nil {
			return c, src, fmt.Errorf("run_model_calls must be an integer")
		}
		src["run_model_calls"] = SourceEnv
	}
	if value, ok := env(EnvVar("decision_timeout_ms")); ok {
		var e error
		if c.DecisionTimeoutMS, e = strconv.Atoi(value); e != nil {
			return c, src, fmt.Errorf("decision_timeout_ms must be an integer")
		}
		src["decision_timeout_ms"] = SourceEnv
	}
	if err := c.readKeyFile(src); err != nil {
		return c, src, err
	}
	return c, src, c.validate()
}

// readKeyFile reads api_key_file into APIKey when api_key is unset or the
// key file comes from a higher-precedence source; on a tie api_key wins.
func (c *Config) readKeyFile(src Sources) error {
	keySrc, fileSrc := src.Of("api_key"), src.Of("api_key_file")
	if c.APIKeyFile == "" || (c.APIKey != "" && fileSrc.rank() <= keySrc.rank()) {
		return nil
	}
	path := c.APIKeyFile
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		h, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		path = filepath.Join(h, path[2:])
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read api_key_file: %w", err)
	}
	c.APIKey = strings.TrimSpace(string(key))
	if c.APIKey == "" {
		return fmt.Errorf("api_key_file is empty")
	}
	src[KeyFromFile] = fileSrc
	return nil
}

// validate holds the rules Load enforces whatever the source.
func (c Config) validate() error {
	if err := c.flatProfile().validate(); err != nil {
		return err
	}
	if c.PlannerWebSearch && c.LLMAPI != "responses" {
		return fmt.Errorf("planner_web_search requires llm_api responses")
	}
	switch c.DecisionProvider {
	case "", ProviderLLM, ProviderDecisions, ProviderJev, ProviderClef:
	default:
		return fmt.Errorf("decision_provider must be %s or empty", strings.Join(Providers, ", "))
	}
	if c.Provider() == ProviderDecisions && c.DecisionModelName() != "gpt-6-luna" {
		return fmt.Errorf("OpenAI Decisions currently requires decision_model gpt-6-luna")
	}
	if c.Provider() == ProviderClef && c.DecisionModelName() != "clef" && c.DecisionModelName() != "clef-flash" {
		return fmt.Errorf("clef requires decision_model clef or clef-flash")
	}
	if c.JevLike() && c.JevEndpoint == "" {
		return fmt.Errorf("decision_provider %s needs jev_endpoint", c.Provider())
	}
	switch c.Escalation {
	case "", "llm", "none":
	default:
		return fmt.Errorf("escalation must be llm or none")
	}
	switch c.ComputerUse {
	case "", "on", "off":
	default:
		return fmt.Errorf("computer_use must be on or off")
	}
	switch c.UpdateCheck {
	case "", "on", "off":
	default:
		return fmt.Errorf("update_check must be on or off")
	}
	if _, err := stopkey.Parse(c.StopHotkey); err != nil {
		return err
	}
	if c.RunModelCalls < 0 || c.RunModelCalls > 1000 {
		return fmt.Errorf("run_model_calls must be 0–1000")
	}
	if c.DecisionTimeoutMS < 100 || c.DecisionTimeoutMS > 60000 {
		return fmt.Errorf("decision_timeout_ms must be 100–60000")
	}
	if c.TimeoutSeconds < 1 || c.TimeoutSeconds > 600 {
		return fmt.Errorf("timeout_seconds must be 1–600")
	}
	if c.JevEndpoint != "" {
		if u, e := url.Parse(c.JevEndpoint); e != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return fmt.Errorf("invalid API URL")
		}
	}
	return nil
}

func (c Config) Timeout() time.Duration { return time.Duration(c.TimeoutSeconds) * time.Second }
func (c Config) DecisionTimeout() time.Duration {
	if c.DecisionTimeoutMS == 0 {
		return 5 * time.Second
	}
	return time.Duration(c.DecisionTimeoutMS) * time.Millisecond
}

// SpendLedgerPath never falls back to the current directory when the user's
// home is unavailable: choosing a different default ledger would reset spend.
func (c Config) SpendLedgerPath() (string, error) {
	path := c.SpendLedger
	if path == "" {
		path = "~/.aliceloop/spend.json"
	}
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve spend ledger: %w", err)
		}
		path = filepath.Join(home, path[2:])
	}
	return path, nil
}
