package webui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/harness"
)

// withoutEnv unsets every ALICELOOP_* variable for the test, so the
// settings come from the test's config.yaml alone.
func withoutEnv(t *testing.T) {
	for _, entry := range os.Environ() {
		name := strings.SplitN(entry, "=", 2)[0]
		if strings.HasPrefix(name, "ALICELOOP_") {
			value := os.Getenv(name)
			os.Unsetenv(name)
			t.Cleanup(func() { os.Setenv(name, value) })
		}
	}
}

func (c *console) writeConfig(content string) {
	c.t.Helper()
	if err := os.MkdirAll(c.home, 0o700); err != nil {
		c.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.home, "config.yaml"), []byte(content), 0o600); err != nil {
		c.t.Fatal(err)
	}
}

func (c *console) readConfig() string {
	c.t.Helper()
	b, err := os.ReadFile(filepath.Join(c.home, "config.yaml"))
	if err != nil {
		c.t.Fatal(err)
	}
	return string(b)
}

const secret = "sk-test-never-echoed"

func TestSettingsRoundTripNeverEchoesTheKey(t *testing.T) {
	withoutEnv(t)
	c := newConsole(t)
	c.writeConfig("# my setup\nmaa_lib_path: /opt/maa\nmodel: gpt-6-astra\nllm_api: responses\nreasoning_effort: low\n")
	var v settingsView
	if code := c.do("GET", "/api/settings", nil, &v); code != 200 || v.Error != "" {
		t.Fatalf("get: %d %+v", code, v)
	}
	if f := v.Fields["model"]; f.Value != "gpt-6-astra" || f.Source != config.SourceFile || f.Env != "ALICELOOP_MODEL" {
		t.Fatalf("model %+v", f)
	}
	if f := v.Fields["base_url"]; f.Source != config.SourceDefault || *v.Fields["api_key"].Set || v.Price == nil || !v.Price.Builtin {
		t.Fatalf("defaults %+v %+v", f, v)
	}
	if v.Listed || v.Active != config.DefaultProfile || len(v.Profiles) != 1 || !v.Profiles[0].InUse || v.Profiles[0].Key != config.KeyAbsent {
		t.Fatalf("the flat keys as the profile default: %+v", v)
	}
	// The first edit turns the flat keys into the list; the key goes to
	// keys/default, never into config.yaml.
	body := map[string]any{"model": "local-model", "llm_api": "chat_completions", "reasoning_effort": "", "base_url": "http://127.0.0.1:9/v1",
		"api_key": secret, "pricing": map[string]any{"input_usd_per_m": 0.5, "output_usd_per_m": 2}}
	var raw []byte
	if code := c.do("PUT", "/api/settings/profiles/default", body, &raw); code != 200 || strings.Contains(string(raw), secret) {
		t.Fatalf("put: %d %s", code, raw)
	}
	if code := c.do("PUT", "/api/settings", map[string]any{"budget_usd": 3}, &raw); code != 200 {
		t.Fatalf("budget: %d %s", code, raw)
	}
	file := c.readConfig()
	for _, want := range []string{"# my setup", "maa_lib_path: /opt/maa", "providers:", "name: default", "model: local-model", "input_usd_per_m: 0.5", "active: default", "budget_usd: 3"} {
		if !strings.Contains(file, want) {
			t.Fatalf("%q missing from\n%s", want, file)
		}
	}
	if strings.Contains(file, "reasoning_effort") || strings.Contains(file, secret) || strings.Contains(file, "api_key") {
		t.Fatalf("an emptied field or the key stayed in the file:\n%s", file)
	}
	if key, err := os.ReadFile(filepath.Join(c.home, "keys", "default")); err != nil || strings.TrimSpace(string(key)) != secret {
		t.Fatalf("key file: %q %v", key, err)
	}
	if code := c.do("GET", "/api/settings", nil, &raw); code != 200 || strings.Contains(string(raw), secret) {
		t.Fatalf("get echoed the key: %s", raw)
	}
	c.do("GET", "/api/settings", nil, &v)
	if f := v.Fields["api_key"]; !*f.Set || f.Source != config.SourceFile || f.Via != "api_key_file" || f.Value != nil {
		t.Fatalf("api key %+v", f)
	}
	if v.Price == nil || v.Price.Builtin || v.Price.InputUSDPerM != 0.55 || v.Fields["reasoning_effort"].Source != config.SourceDefault || !v.Listed || v.Profiles[0].Key != config.KeyPresent {
		t.Fatalf("configured price %+v", v)
	}
	// An invalid edit is refused and leaves the file as it was; the
	// profile's fields are no longer global settings.
	for _, bad := range []map[string]any{
		{"pricing": map[string]any{"output_usd_per_m": 0}},
		{"llm_api": "messages"},
		{"base_url": "ftp://x"},
	} {
		var e map[string]any
		if code := c.do("PUT", "/api/settings/profiles/default", bad, &e); code != 400 || c.readConfig() != file {
			t.Fatalf("%v: %d %v", bad, code, e)
		}
	}
	var e map[string]any
	if code := c.do("PUT", "/api/settings", map[string]any{"model": "x"}, &e); code != 400 {
		t.Fatalf("a profile field as a global setting: %d %v", code, e)
	}
	// A setting the environment overrides is read-only in the profile in use.
	t.Setenv("ALICELOOP_MODEL", "env-model")
	c.do("GET", "/api/settings", nil, &v)
	if f := v.Fields["model"]; f.Value != "env-model" || f.Source != config.SourceEnv {
		t.Fatalf("env model %+v", f)
	}
	if code := c.do("PUT", "/api/settings/profiles/default", map[string]any{"model": "other"}, &e); code != 409 || !strings.Contains(e["error"].(string), "ALICELOOP_MODEL") {
		t.Fatalf("env override: %d %v", code, e)
	}
	if code := c.do("PUT", "/api/settings/profiles/default", map[string]any{"clear_api_key": true}, &v); code != 200 || *v.Fields["api_key"].Set {
		t.Fatalf("clear key: %d %+v", code, v.Fields["api_key"])
	}
	if _, err := os.Stat(filepath.Join(c.home, "keys", "default")); !os.IsNotExist(err) {
		t.Fatalf("the key file stayed: %v", err)
	}
}

// A build started after a PUT uses the saved endpoint, model and price,
// not the console's startup configuration.
func TestBuildAfterPutUsesTheNewSettings(t *testing.T) {
	withoutEnv(t)
	server, err := harness.StartScript([]harness.ScriptStep{{Calls: []harness.ScriptCall{{Name: "ask_user", Args: map[string]any{"reason": "the task book leaves it open", "questions": []map[string]any{{
		"id": "first", "header": nil, "question": "Which daily first?", "options": []any{map[string]any{"label": "mail", "description": nil}, map[string]any{"label": "shop", "description": nil}}, "multi_select": false, "kind": nil}}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	c := newConsole(t)
	c.writeConfig("model: gpt-6-astra\nllm_api: responses\nreasoning_effort: low\n")
	start := map[string]any{"name": "daily", "task": "Collect the mail.", "caps": map[string]any{"budget_usd": 1, "max_tool_calls": 5, "max_inputs": 0, "timeout_minutes": 5}}
	var e map[string]any
	if code := c.do("POST", "/api/cooks", start, &e); code != 400 || !strings.Contains(e["error"].(string), "API key") {
		t.Fatalf("a build without a key: %d %v", code, e)
	}
	put := map[string]any{"base_url": server.URL, "model": "local-model", "llm_api": "chat_completions", "reasoning_effort": "", "api_key": secret}
	if code := c.do("PUT", "/api/settings/profiles/default", put, &e); code != 200 {
		t.Fatalf("put: %d %v", code, e)
	}
	if code := c.do("POST", "/api/cooks", start, &e); code != 400 || !strings.Contains(e["error"].(string), "pricing.input_usd_per_m") || server.Requests() != 0 {
		t.Fatalf("an unpriced model: %d %v", code, e)
	}
	var tested map[string]any
	if code := c.do("POST", "/api/settings/test", map[string]any{}, &tested); code != 502 || !strings.Contains(tested["error"].(string), "pricing") || server.Requests() != 0 {
		t.Fatalf("an unpriced connection test: %d %v", code, tested)
	}
	if code := c.do("PUT", "/api/settings/profiles/default", map[string]any{"pricing": map[string]any{"input_usd_per_m": 1, "output_usd_per_m": 4}}, &e); code != 200 {
		t.Fatalf("price: %d %v", code, e)
	}
	if code := c.do("POST", "/api/settings/test", map[string]any{}, &tested); code != 200 || tested["reply"] == "" || tested["model"] != "local-model" || !strings.Contains(string(server.LastBody()), `"local-model"`) {
		t.Fatalf("connection test: %d %v", code, tested)
	}
	var st buildStatus
	if code := c.do("POST", "/api/cooks", start, &st); code != 200 || st.Model != "local-model" || st.BaseURL != server.URL || st.Profile != config.DefaultProfile {
		t.Fatalf("start: %d %+v", code, st)
	}
	waitFor(t, func() bool {
		var cur buildStatus
		c.do("GET", "/api/cooks/"+st.ID, nil, &cur)
		if cur.Ended != nil {
			t.Fatalf("the build ended: %+v", cur)
		}
		return cur.Question != nil && cur.Counters.SpentUSD > 0
	})
	if body := string(server.LastBody()); !strings.Contains(body, `"local-model"`) || !strings.Contains(body, "max_completion_tokens") {
		t.Fatalf("the request did not use the saved settings: %.300s", body)
	}
	if code := c.do("POST", "/api/cooks/"+st.ID+"/stop", nil, &st); code != 200 {
		t.Fatalf("stop: %d", code)
	}
}
