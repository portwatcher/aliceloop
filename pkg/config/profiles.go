package config

import (
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Profile is one named way to reach a model, an entry of config.yaml's
// providers list: an OpenAI-compatible endpoint with its key file and
// price (kind api), or a local coding agent's subscription (claude_code,
// codex). The active profile's fields become Config's flat ones
// (LLMProvider, BaseURL, Model, ...), so everything downstream reads one
// configuration as before. A key never sits in config.yaml: an api profile
// reads api_key_file, or else its managed file ~/.aliceloop/keys/<name>.
type Profile struct {
	Name            string  `yaml:"name" json:"name"`
	Kind            string  `yaml:"kind,omitempty" json:"kind"`
	BaseURL         string  `yaml:"base_url,omitempty" json:"base_url,omitempty"`
	Model           string  `yaml:"model,omitempty" json:"model,omitempty"`
	LLMAPI          string  `yaml:"llm_api,omitempty" json:"llm_api,omitempty"`
	ReasoningEffort string  `yaml:"reasoning_effort,omitempty" json:"reasoning_effort,omitempty"`
	APIKeyFile      string  `yaml:"api_key_file,omitempty" json:"api_key_file,omitempty"`
	Pricing         Pricing `yaml:"pricing,omitempty" json:"pricing"`
	AgentPath       string  `yaml:"agent_path,omitempty" json:"agent_path,omitempty"`
	AgentModel      string  `yaml:"agent_model,omitempty" json:"agent_model,omitempty"`
}

// DefaultProfile names the implicit profile the flat keys form when
// config.yaml has no providers list.
const DefaultProfile = "default"

// Options adjust Parse. Provider picks the profile for one invocation
// (--provider), above ALICELOOP_PROVIDER and the file's active. KeysDir
// holds the profiles' managed key files (default ~/.aliceloop/keys).
type Options struct {
	Provider string
	KeysDir  string
}

// KeysDir is ~/.aliceloop/keys, where the Settings page writes keys.
func KeysDir() string { return filepath.Join(HomeDir(), "keys") }

var profileName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)

// ValidProfileName reports whether name may name a profile: it is also
// the managed key file's name, so it stays a plain file name.
func ValidProfileName(name string) bool { return profileName.MatchString(name) }

// profileKeys are the top-level keys a profile holds. With a providers
// list they belong in a profile; a top-level one is refused as ambiguous.
var profileKeys = []string{"llm_provider", "agent_path", "agent_model", "api_key", "api_key_file", "base_url", "model", "llm_api", "reasoning_effort", "pricing"}

// profileFields are the keys a providers entry may carry.
var profileFields = map[string]bool{"name": true, "kind": true, "base_url": true, "model": true, "llm_api": true, "reasoning_effort": true,
	"api_key_file": true, "pricing": true, "agent_path": true, "agent_model": true}

// KindName is the effective kind ("" is api).
func (p Profile) KindName() string {
	if p.Kind == "" {
		return LLMProviderAPI
	}
	return p.Kind
}

// Agent reports whether the profile is a coding agent's subscription.
func (p Profile) Agent() bool { return p.KindName() != LLMProviderAPI }

// ManagedKeyFile is the key file the Settings page writes for the
// profile: keysDir/<name>.
func (p Profile) ManagedKeyFile(keysDir string) string { return filepath.Join(keysDir, p.Name) }

// KeyFile is the file the profile's key is read from: api_key_file, else
// the managed file when it exists, else "".
func (p Profile) KeyFile(keysDir string) string {
	if p.APIKeyFile != "" {
		return expandHome(p.APIKeyFile)
	}
	if p.Name != "" && keysDir != "" && fileExists(p.ManagedKeyFile(keysDir)) {
		return p.ManagedKeyFile(keysDir)
	}
	return ""
}

// Key states (KeyState): a key file to read, none yet, or an api_key_file
// that names a file that is not there.
const (
	KeyPresent = "present"
	KeyAbsent  = "absent"
	KeyMissing = "missing"
)

// KeyState says whether an api profile has its key file, without reading
// the key.
func (p Profile) KeyState(keysDir string) string {
	switch path := p.KeyFile(keysDir); {
	case path == "":
		return KeyAbsent
	case fileExists(path):
		return KeyPresent
	}
	return KeyMissing
}

// Profiles is the profile set: the providers list, or the flat keys as the
// one profile named default.
func (c Config) Profiles() []Profile {
	if len(c.Providers) > 0 {
		return c.Providers
	}
	p := c.flatProfile()
	p.Name = DefaultProfile
	return []Profile{p}
}

// flatProfile is the flat fields as a profile named after the active one.
func (c Config) flatProfile() Profile {
	return Profile{Name: c.Profile, Kind: c.LLMProvider, BaseURL: c.BaseURL, Model: c.Model, LLMAPI: c.LLMAPI, ReasoningEffort: c.ReasoningEffort,
		APIKeyFile: c.APIKeyFile, Pricing: c.Pricing, AgentPath: c.AgentPath, AgentModel: c.AgentModel}
}

// selectProfile picks the profile in use — Options.Provider, else
// ALICELOOP_PROVIDER, else the file's active, else the first — and copies
// its fields over the flat ones, marked as the file's; the environment
// then overrides them as it overrides any file value.
func (c *Config) selectProfile(file []byte, src Sources, env func(string) (string, bool), o Options) error {
	want, from := c.Active, src.Of("active")
	if v, ok := env(EnvVar("active")); ok && strings.TrimSpace(v) != "" {
		want, from = strings.TrimSpace(v), SourceEnv
	}
	if o.Provider != "" {
		want, from = o.Provider, SourceFlag
	}
	if len(c.Providers) == 0 {
		if want != "" && want != DefaultProfile {
			return fmt.Errorf("no provider profile named %q: config.yaml has no providers list, so its flat settings are the one profile %q", want, DefaultProfile)
		}
		c.Profile = DefaultProfile
		if from != SourceDefault {
			src["active"] = from
		}
		return nil
	}
	for _, key := range profileKeys {
		if src.Of(key) == SourceFile {
			return fmt.Errorf("%s is set at the top of config.yaml beside a providers list; move it into a profile", key)
		}
	}
	if err := checkProfileFields(file); err != nil {
		return err
	}
	names := map[string]bool{}
	for i, p := range c.Providers {
		if !ValidProfileName(p.Name) {
			return fmt.Errorf("providers[%d]: name %q must be letters, digits, _ . - (at most 64)", i, p.Name)
		}
		if names[p.Name] {
			return fmt.Errorf("providers: the name %q is used twice", p.Name)
		}
		names[p.Name] = true
		if err := p.validate(); err != nil {
			return fmt.Errorf("provider %s: %w", p.Name, err)
		}
	}
	if want == "" {
		want = c.Providers[0].Name
	}
	var p *Profile
	for i := range c.Providers {
		if c.Providers[i].Name == want {
			p = &c.Providers[i]
		}
	}
	if p == nil {
		list := make([]string, len(c.Providers))
		for i, q := range c.Providers {
			list[i] = q.Name
		}
		where := "active"
		if from != SourceFile {
			where = map[Source]string{SourceEnv: EnvVar("active"), SourceFlag: "--provider"}[from]
		}
		return fmt.Errorf("%s names %q, which is no provider profile (have: %s)", where, want, strings.Join(list, ", "))
	}
	c.Profile, src["active"] = p.Name, from
	if from == SourceDefault {
		delete(src, "active")
	}
	set := func(key string, dst *string, v string) {
		if v != "" {
			*dst, src[key] = v, SourceFile
		}
	}
	set("llm_provider", &c.LLMProvider, p.Kind)
	set("base_url", &c.BaseURL, p.BaseURL)
	set("model", &c.Model, p.Model)
	set("llm_api", &c.LLMAPI, p.LLMAPI)
	set("reasoning_effort", &c.ReasoningEffort, p.ReasoningEffort)
	set("agent_path", &c.AgentPath, p.AgentPath)
	set("agent_model", &c.AgentModel, p.AgentModel)
	set("api_key_file", &c.APIKeyFile, p.KeyFile(o.KeysDir))
	if p.Pricing.InputUSDPerM != 0 {
		c.Pricing.InputUSDPerM, src["pricing.input_usd_per_m"] = p.Pricing.InputUSDPerM, SourceFile
	}
	if p.Pricing.OutputUSDPerM != 0 {
		c.Pricing.OutputUSDPerM, src["pricing.output_usd_per_m"] = p.Pricing.OutputUSDPerM, SourceFile
	}
	return nil
}

// checkProfileFields refuses a providers entry's unknown key, above all a
// key in clear.
func checkProfileFields(file []byte) error {
	var raw struct {
		Providers []map[string]any `yaml:"providers"`
	}
	if err := yaml.Unmarshal(file, &raw); err != nil {
		return err
	}
	for i, entry := range raw.Providers {
		for key := range entry {
			switch {
			case key == "api_key":
				return fmt.Errorf("providers[%d]: an API key does not go into config.yaml; put it in ~/.aliceloop/keys/<name> or a file named by api_key_file", i)
			case !profileFields[key]:
				return fmt.Errorf("providers[%d]: unknown key %s", i, key)
			}
		}
	}
	return nil
}

// validate holds a profile's own rules; Config.validate applies them to
// the profile in use, whatever set its fields.
func (p Profile) validate() error {
	switch p.Kind {
	case "", LLMProviderAPI, LLMProviderClaudeCode, LLMProviderCodex:
	default:
		return fmt.Errorf("llm_provider (a profile's kind) must be %s or empty", strings.Join(LLMProviders, ", "))
	}
	if p.AgentModel != "" && strings.ContainsAny(p.AgentModel, " \t\r\n\"'") {
		return fmt.Errorf("agent_model must be one model name")
	}
	if p.LLMAPI != "" && p.LLMAPI != "chat_completions" && p.LLMAPI != "responses" {
		return fmt.Errorf("llm_api must be responses or chat_completions")
	}
	switch p.ReasoningEffort {
	case "", "none", "minimal", "low", "medium", "high", "xhigh", "max":
	default:
		return fmt.Errorf("invalid reasoning_effort")
	}
	// Astra's own API contract, not a spend rule; other models are free.
	if p.Model == "gpt-6-astra" && (p.LLMAPI != "responses" || p.ReasoningEffort == "none" || p.ReasoningEffort == "minimal") {
		return fmt.Errorf("gpt-6-astra requires llm_api responses and reasoning_effort low, medium, high, xhigh, or max")
	}
	for key, v := range map[string]float64{"pricing.input_usd_per_m": p.Pricing.InputUSDPerM, "pricing.output_usd_per_m": p.Pricing.OutputUSDPerM} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > MaxPriceUSDPerM {
			return fmt.Errorf("%s must be a price in (0, %d] USD per million tokens", key, MaxPriceUSDPerM)
		}
	}
	if (p.Pricing.InputUSDPerM > 0) != (p.Pricing.OutputUSDPerM > 0) {
		return fmt.Errorf("pricing needs both input_usd_per_m and output_usd_per_m (%s, %s)", EnvVar("pricing.input_usd_per_m"), EnvVar("pricing.output_usd_per_m"))
	}
	if p.BaseURL != "" {
		if u, e := url.Parse(p.BaseURL); e != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return fmt.Errorf("invalid API URL")
		}
	}
	return nil
}

// FileProfiles reads config.yaml's profile set as written, without
// defaults or the environment: its providers list and active, or its flat
// keys as the profile default. Key is a flat api_key in clear, which the
// Settings page moves into the profile's key file when it writes a list.
func FileProfiles(file []byte) (ps []Profile, active, key string, err error) {
	var c Config
	if err = yaml.Unmarshal(file, &c); err != nil {
		return nil, "", "", err
	}
	if len(c.Providers) > 0 {
		return append([]Profile(nil), c.Providers...), c.Active, "", nil
	}
	p := c.flatProfile()
	p.Name = DefaultProfile
	return []Profile{p}, DefaultProfile, c.APIKey, nil
}

// SetProfiles returns file with its providers list and active replaced and
// the flat profile keys removed; every other key and comment stays.
func SetProfiles(file []byte, ps []Profile, active string) ([]byte, error) {
	changes := []Change{{Key: "providers", Value: ps}, {Key: "active", Value: active}}
	for _, key := range profileKeys {
		changes = append(changes, Change{Key: key})
	}
	return Apply(file, changes)
}

// WriteKeyFile writes a profile's managed key file, mode 0600 in a 0700
// directory.
func WriteKeyFile(path, key string) error {
	return WriteFile(path, []byte(strings.TrimSpace(key)+"\n"))
}

func expandHome(path string) string {
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, path[2:])
		}
	}
	return path
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}
