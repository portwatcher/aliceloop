package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const twoProfiles = `maa_lib_path: /opt/maa
budget_usd: 3
providers:
  - name: gateway
    kind: api
    base_url: https://gateway.example/v1
    model: local-model
    llm_api: chat_completions
    pricing: {input_usd_per_m: 0.5, output_usd_per_m: 2}
  - name: sub
    kind: codex
    agent_model: gpt-6-astra
    reasoning_effort: high
active: sub
`

// A providers list: active picks the profile, whose fields become the
// flat ones as the file's; ALICELOOP_PROVIDER beats active and the
// --provider option beats both; ALICELOOP_* still overrides a field of
// whichever profile is in use.
func TestProfilesSelectTheActiveOneWithPrecedence(t *testing.T) {
	keys := t.TempDir()
	o := Options{KeysDir: keys}
	c, src, err := ParseWith([]byte(twoProfiles), envOf(nil), o)
	if err != nil {
		t.Fatal(err)
	}
	if c.Profile != "sub" || c.LLMProviderName() != LLMProviderCodex || c.AgentModel != "gpt-6-astra" || c.ReasoningEffort != "high" || c.Model != "gpt-4o-mini" || c.BudgetUSD != 3 || c.MAALibPath != "/opt/maa" {
		t.Fatalf("active sub: %+v", c)
	}
	if src.Of("active") != SourceFile || src.Of("agent_model") != SourceFile || src.Of("model") != SourceDefault {
		t.Fatalf("sources %v", src)
	}
	if ps := c.Profiles(); len(ps) != 2 || ps[0].Name != "gateway" || ps[1].KindName() != LLMProviderCodex {
		t.Fatalf("profiles %+v", ps)
	}
	c, src, err = ParseWith([]byte(twoProfiles), envOf(map[string]string{"ALICELOOP_PROVIDER": "gateway", "ALICELOOP_MODEL": "env-model"}), o)
	if err != nil || c.Profile != "gateway" || c.AgentProvider() || c.BaseURL != "https://gateway.example/v1" || c.Model != "env-model" || c.Pricing != (Pricing{0.5, 2}) {
		t.Fatalf("env picks gateway: %+v %v", c, err)
	}
	if src.Of("active") != SourceEnv || src.Of("model") != SourceEnv || src.Of("base_url") != SourceFile || src.Of("pricing.output_usd_per_m") != SourceFile {
		t.Fatalf("env sources %v", src)
	}
	c, src, err = ParseWith([]byte(twoProfiles), envOf(map[string]string{"ALICELOOP_PROVIDER": "gateway"}), Options{Provider: "sub", KeysDir: keys})
	if err != nil || c.Profile != "sub" || src.Of("active") != SourceFlag {
		t.Fatalf("flag beats env: %+v %v", c, err)
	}
	// Without active the first profile is in use.
	c, src, err = ParseWith([]byte(strings.Replace(twoProfiles, "active: sub\n", "", 1)), envOf(nil), o)
	if err != nil || c.Profile != "gateway" || src.Of("active") != SourceDefault {
		t.Fatalf("first: %+v %v", c, err)
	}
}

// Flat keys still work: they are the one profile named default, which
// --provider may name and nothing else.
func TestFlatKeysAreTheDefaultProfile(t *testing.T) {
	file := []byte("model: local-model\nbase_url: http://127.0.0.1:9/v1\napi_key: inline\n")
	c, src, err := Parse(file, envOf(nil))
	if err != nil || c.Profile != DefaultProfile || c.Model != "local-model" || c.APIKey != "inline" || src.Of("active") != SourceDefault {
		t.Fatalf("flat: %+v %v", c, err)
	}
	if ps := c.Profiles(); len(ps) != 1 || ps[0].Name != DefaultProfile || ps[0].Model != "local-model" {
		t.Fatalf("implicit profile %+v", ps)
	}
	if c, _, err := ParseWith(file, envOf(nil), Options{Provider: DefaultProfile}); err != nil || c.Model != "local-model" {
		t.Fatalf("--provider default: %v", err)
	}
	for _, bad := range []Options{{Provider: "other"}} {
		if _, _, err := ParseWith(file, envOf(nil), bad); err == nil || !strings.Contains(err.Error(), "no providers list") {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	if _, _, err := Parse(file, envOf(map[string]string{"ALICELOOP_PROVIDER": "other"})); err == nil {
		t.Fatal("ALICELOOP_PROVIDER naming nothing accepted")
	}
}

func TestProfileValidation(t *testing.T) {
	for name, content := range map[string]string{
		"duplicate":          "providers:\n  - {name: a}\n  - {name: a, kind: codex}\n",
		"active nothing":     "providers:\n  - {name: a}\nactive: b\n",
		"bad name":           "providers:\n  - {name: ../up}\n",
		"empty name":         "providers:\n  - {kind: codex}\n",
		"bad kind":           "providers:\n  - {name: a, kind: gemini}\n",
		"key in clear":       "providers:\n  - {name: a, api_key: sk-x}\n",
		"unknown key":        "providers:\n  - {name: a, modle: x}\n",
		"flat beside list":   "model: x\nproviders:\n  - {name: a}\n",
		"other profile bad":  "providers:\n  - {name: a}\n  - {name: b, llm_api: messages}\n",
		"one price":          "providers:\n  - {name: a, pricing: {input_usd_per_m: 1}}\n",
		"astra without resp": "providers:\n  - {name: a, model: gpt-6-astra}\n",
		"missing key file":   "providers:\n  - {name: a, api_key_file: /nowhere/absent-key}\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := ParseWith([]byte(content), envOf(nil), Options{KeysDir: t.TempDir()}); err == nil {
				t.Fatalf("accepted:\n%s", content)
			}
		})
	}
	_, _, err := ParseWith([]byte("providers:\n  - {name: a}\n  - {name: b}\nactive: c\n"), envOf(nil), Options{KeysDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), `"c"`) || !strings.Contains(err.Error(), "a, b") {
		t.Fatalf("active error names the choices: %v", err)
	}
}

// An api profile reads its managed key file, keys/<name>, unless
// api_key_file names another; ALICELOOP_API_KEY still wins.
func TestProfileKeyFiles(t *testing.T) {
	home := isolatedConfig(t, "providers:\n  - {name: gw, base_url: 'http://127.0.0.1:9/v1', model: m}\n  - {name: own, api_key_file: ~/own-key}\n")
	c, _, err := LoadPath(Path())
	if err != nil || c.APIKey != "" || c.APIKeyFile != "" {
		t.Fatalf("no key yet: %+v %v", c, err)
	}
	managed := filepath.Join(HomeDir(), "keys", "gw")
	if err := WriteKeyFile(managed, "  sk-managed \n"); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(managed); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("key file mode: %v %v", st.Mode(), err)
		}
		if st, err := os.Stat(filepath.Dir(managed)); err != nil || st.Mode().Perm() != 0o700 {
			t.Fatalf("keys dir mode: %v %v", st.Mode(), err)
		}
	}
	c, src, err := LoadPath(Path())
	if err != nil || c.APIKey != "sk-managed" || c.APIKeyFile != managed || src[KeyFromFile] != SourceFile {
		t.Fatalf("managed key: %+v %v", c, err)
	}
	os.WriteFile(filepath.Join(home, "own-key"), []byte("sk-own"), 0o600)
	if c, _, err = LoadPathWith(Path(), Options{Provider: "own"}); err != nil || c.APIKey != "sk-own" {
		t.Fatalf("api_key_file: %+v %v", c, err)
	}
	t.Setenv("ALICELOOP_API_KEY", "sk-env")
	if c, _, err = LoadPath(Path()); err != nil || c.APIKey != "sk-env" {
		t.Fatalf("env key: %v", err)
	}
}

// The Settings page's edit: the flat keys become a list with the profile
// default, the key in clear is handed back to go to a key file, and every
// other key and comment stays.
func TestSetProfilesConvertsFlatKeys(t *testing.T) {
	file := []byte("# mine\nmaa_lib_path: /opt/maa\nmodel: local-model\napi_key: sk-inline\npricing:\n  input_usd_per_m: 1\n  output_usd_per_m: 2\nbudget_usd: 4\n")
	ps, active, key, err := FileProfiles(file)
	if err != nil || len(ps) != 1 || ps[0].Name != DefaultProfile || ps[0].Model != "local-model" || ps[0].BaseURL != "" || ps[0].Pricing != (Pricing{1, 2}) || active != DefaultProfile || key != "sk-inline" {
		t.Fatalf("file profiles %+v %q %q %v", ps, active, key, err)
	}
	ps = append(ps, Profile{Name: "sub", Kind: LLMProviderClaudeCode})
	next, err := SetProfiles(file, ps, "sub")
	if err != nil {
		t.Fatal(err)
	}
	text := string(next)
	for _, want := range []string{"# mine", "maa_lib_path: /opt/maa", "budget_usd: 4", "providers:", "name: default", "model: local-model", "kind: claude_code", "active: sub"} {
		if !strings.Contains(text, want) {
			t.Fatalf("%q missing from\n%s", want, text)
		}
	}
	if strings.Contains(text, "sk-inline") || strings.Contains(text, "api_key") {
		t.Fatalf("the key stayed in the file:\n%s", text)
	}
	c, _, err := ParseWith(next, envOf(nil), Options{KeysDir: t.TempDir()})
	if err != nil || c.Profile != "sub" || c.LLMProviderName() != LLMProviderClaudeCode {
		t.Fatalf("reparse: %+v %v", c, err)
	}
	if again, active, _, _ := FileProfiles(next); len(again) != 2 || active != "sub" {
		t.Fatalf("round trip %+v %q", again, active)
	}
}
