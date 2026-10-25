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
)

type Config struct {
	APIKey            string  `yaml:"api_key"`
	APIKeyFile        string  `yaml:"api_key_file"`
	BaseURL           string  `yaml:"base_url"`
	Model             string  `yaml:"model"`
	LLMAPI            string  `yaml:"llm_api"`
	ReasoningEffort   string  `yaml:"reasoning_effort"`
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
}

func HomeDir() string {
	h, e := os.UserHomeDir()
	if e != nil {
		return ".aliceloop"
	}
	return filepath.Join(h, ".aliceloop")
}
func Load() (Config, error) {
	c := Config{BaseURL: "https://api.openai.com/v1", Model: "gpt-4o-mini", DecisionModel: "gpt-6-luna", DecisionTimeoutMS: 5000, ADBPath: "adb", RuntimeDir: filepath.Join(HomeDir(), "runtime"), TimeoutSeconds: 30, SpendLedger: "~/.aliceloop/spend.json"}
	b, e := os.ReadFile(filepath.Join(HomeDir(), "config.yaml"))
	if e == nil {
		if e = yaml.Unmarshal(b, &c); e != nil {
			return c, e
		}
	} else if !os.IsNotExist(e) {
		return c, e
	}
	for name, p := range map[string]*string{"API_KEY": &c.APIKey, "API_KEY_FILE": &c.APIKeyFile, "BASE_URL": &c.BaseURL, "MODEL": &c.Model, "LLM_API": &c.LLMAPI, "REASONING_EFFORT": &c.ReasoningEffort, "DECISION_PROVIDER": &c.DecisionProvider, "DECISION_MODEL": &c.DecisionModel, "JEV_ENDPOINT": &c.JevEndpoint, "JEV_API_KEY": &c.JevAPIKey, "MAA_LIB_PATH": &c.MAALibPath, "MAA_RESOURCE_PATH": &c.MAAResourcePath, "ADB_PATH": &c.ADBPath, "RUNTIME_DIR": &c.RuntimeDir, "SPEND_LEDGER": &c.SpendLedger} {
		if v, ok := os.LookupEnv("ALICELOOP_" + name); ok {
			*p = v
		}
	}
	if value, ok := os.LookupEnv("ALICELOOP_BUDGET_USD"); ok {
		c.BudgetUSD, e = strconv.ParseFloat(value, 64)
		if e != nil {
			return c, fmt.Errorf("budget_usd must be a finite nonnegative number")
		}
	}
	if math.IsNaN(c.BudgetUSD) || math.IsInf(c.BudgetUSD, 0) || c.BudgetUSD < 0 {
		return c, fmt.Errorf("budget_usd must be a finite nonnegative number")
	}
	if value, ok := os.LookupEnv("ALICELOOP_DECISION_TIMEOUT_MS"); ok {
		c.DecisionTimeoutMS, e = strconv.Atoi(value)
		if e != nil {
			return c, fmt.Errorf("decision_timeout_ms must be an integer")
		}
	}
	if c.APIKey == "" && c.APIKeyFile != "" {
		path := c.APIKeyFile
		if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
			h, err := os.UserHomeDir()
			if err != nil {
				return c, err
			}
			path = filepath.Join(h, path[2:])
		}
		key, err := os.ReadFile(path)
		if err != nil {
			return c, fmt.Errorf("read api_key_file: %w", err)
		}
		c.APIKey = strings.TrimSpace(string(key))
		if c.APIKey == "" {
			return c, fmt.Errorf("api_key_file is empty")
		}
	}
	if c.LLMAPI != "" && c.LLMAPI != "chat_completions" && c.LLMAPI != "responses" {
		return c, fmt.Errorf("llm_api must be responses or chat_completions")
	}
	if c.PlannerWebSearch && c.LLMAPI != "responses" {
		return c, fmt.Errorf("planner_web_search requires llm_api responses")
	}
	if c.DecisionProvider != "" && c.DecisionProvider != "openai_decisions" {
		return c, fmt.Errorf("decision_provider must be openai_decisions or empty for legacy selection")
	}
	if c.DecisionProvider == "openai_decisions" && c.DecisionModel != "gpt-6-luna" {
		return c, fmt.Errorf("OpenAI Decisions currently requires decision_model gpt-6-luna")
	}
	if c.DecisionTimeoutMS < 100 || c.DecisionTimeoutMS > 60000 {
		return c, fmt.Errorf("decision_timeout_ms must be 100–60000")
	}
	switch c.ReasoningEffort {
	case "", "none", "minimal", "low", "medium", "high", "xhigh", "max":
	default:
		return c, fmt.Errorf("invalid reasoning_effort")
	}
	if c.Model == "gpt-6-astra" && (c.LLMAPI != "responses" || c.ReasoningEffort == "none" || c.ReasoningEffort == "minimal") {
		return c, fmt.Errorf("gpt-6-astra requires llm_api responses and reasoning_effort low, medium, high, xhigh, or max")
	}
	if c.TimeoutSeconds < 1 || c.TimeoutSeconds > 600 {
		return c, fmt.Errorf("timeout_seconds must be 1–600")
	}
	for _, s := range []string{c.BaseURL, c.JevEndpoint} {
		if s == "" {
			continue
		}
		u, e := url.Parse(s)
		if e != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return c, fmt.Errorf("invalid API URL")
		}
	}
	return c, nil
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
