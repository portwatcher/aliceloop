package webui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/harness"
)

func (c *console) profile(v settingsView, name string) *profileView {
	c.t.Helper()
	for i := range v.Profiles {
		if v.Profiles[i].Name == name {
			return &v.Profiles[i]
		}
	}
	return nil
}

func (c *console) keyFile(name string) string {
	c.t.Helper()
	b, err := os.ReadFile(filepath.Join(c.home, "keys", name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Add, edit, duplicate, activate and delete profiles through the API; the
// flat api_key in clear moves to keys/default on the first edit, and no
// response or config.yaml ever holds a key.
func TestSettingsProfilesAddEditDuplicateDeleteActivate(t *testing.T) {
	withoutEnv(t)
	c := newConsole(t)
	c.writeConfig("maa_lib_path: /opt/maa\nmodel: local-model\nbase_url: http://127.0.0.1:9/v1\napi_key: " + secret + "\n")
	var v settingsView
	add := map[string]any{"name": "gw", "base_url": "http://127.0.0.1:8/v1", "model": "gw-model", "api_key": "sk-gw-never-echoed",
		"pricing": map[string]any{"input_usd_per_m": 1, "output_usd_per_m": 2}}
	var raw []byte
	if code := c.do("POST", "/api/settings/profiles", add, &raw); code != 200 || strings.Contains(string(raw), "sk-gw") || strings.Contains(string(raw), secret) {
		t.Fatalf("add: %d %s", code, raw)
	}
	file := c.readConfig()
	if strings.Contains(file, secret) || strings.Contains(file, "sk-gw") || !strings.Contains(file, "name: gw") || !strings.Contains(file, "active: default") || !strings.Contains(file, "maa_lib_path: /opt/maa") {
		t.Fatalf("config.yaml after add:\n%s", file)
	}
	if c.keyFile("default") != secret || c.keyFile("gw") != "sk-gw-never-echoed" {
		t.Fatalf("key files %q %q", c.keyFile("default"), c.keyFile("gw"))
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(filepath.Join(c.home, "keys", "gw")); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("key file mode %v %v", st, err)
		}
	}
	c.do("GET", "/api/settings", nil, &v)
	if !v.Listed || v.Active != "default" || len(v.Profiles) != 2 || !c.profile(v, "default").InUse || c.profile(v, "gw").Key != config.KeyPresent || c.profile(v, "gw").Tested != nil {
		t.Fatalf("view %+v", v.Profiles)
	}
	// A codex profile beside it.
	if code := c.do("POST", "/api/settings/profiles", map[string]any{"name": "sub", "kind": "codex", "agent_model": "gpt-6-astra"}, &v); code != 200 || c.profile(v, "sub").SignedIn == "" {
		t.Fatalf("add codex: %d %+v", code, v.Profiles)
	}
	// Refusals leave the file alone: a duplicate name, a bad name, a bad
	// field, an unknown profile, deleting the active one.
	before := c.readConfig()
	var e map[string]any
	for _, tc := range []struct {
		method, path string
		body         any
		code         int
	}{
		{"POST", "/api/settings/profiles", map[string]any{"name": "gw"}, 409},
		{"POST", "/api/settings/profiles", map[string]any{"name": "../up"}, 400},
		{"POST", "/api/settings/profiles", map[string]any{"name": "x", "llm_api": "messages"}, 400},
		{"PUT", "/api/settings/profiles/nothing", map[string]any{"model": "m"}, 404},
		{"PUT", "/api/settings/profiles/gw", map[string]any{"name": "sub"}, 409},
		{"POST", "/api/settings/profiles/gw/duplicate", map[string]any{"name": "sub"}, 409},
		{"DELETE", "/api/settings/profiles/default", nil, 409},
		{"POST", "/api/settings/active", map[string]any{"name": "nothing"}, 404},
	} {
		if code := c.do(tc.method, tc.path, tc.body, &e); code != tc.code || c.readConfig() != before {
			t.Fatalf("%s %s %v: %d %v", tc.method, tc.path, tc.body, code, e)
		}
	}
	// Duplicate copies the fields and the key file; rename moves both.
	if code := c.do("POST", "/api/settings/profiles/gw/duplicate", map[string]any{"name": "gw2"}, &v); code != 200 || c.profile(v, "gw2") == nil || c.profile(v, "gw2").Model != "gw-model" {
		t.Fatalf("duplicate: %d %+v", code, v.Profiles)
	}
	if c.keyFile("gw2") != "sk-gw-never-echoed" {
		t.Fatalf("duplicated key %q", c.keyFile("gw2"))
	}
	if code := c.do("PUT", "/api/settings/profiles/gw2", map[string]any{"name": "gw-big", "model": "big-model"}, &v); code != 200 || c.profile(v, "gw-big").Model != "big-model" || c.profile(v, "gw2") != nil {
		t.Fatalf("rename: %d %+v", code, v.Profiles)
	}
	if c.keyFile("gw-big") != "sk-gw-never-echoed" || c.keyFile("gw2") != "" {
		t.Fatalf("renamed key %q %q", c.keyFile("gw-big"), c.keyFile("gw2"))
	}
	// Activate switches what the fields and a cook use.
	if code := c.do("POST", "/api/settings/active", map[string]any{"name": "gw"}, &v); code != 200 || v.Active != "gw" || v.Fields["model"].Value != "gw-model" || !c.profile(v, "gw").InUse || v.Price == nil {
		t.Fatalf("activate: %d %s %+v", code, v.Active, v.Fields["model"])
	}
	if !strings.Contains(c.readConfig(), "active: gw") {
		t.Fatalf("active not saved:\n%s", c.readConfig())
	}
	// Delete removes the profile and its managed key file.
	if code := c.do("DELETE", "/api/settings/profiles/gw-big", nil, &v); code != 200 || c.profile(v, "gw-big") != nil || c.keyFile("gw-big") != "" {
		t.Fatalf("delete: %d %+v", code, v.Profiles)
	}
	if code := c.do("DELETE", "/api/settings/profiles/default", nil, &v); code != 200 || c.keyFile("default") != "" || len(v.Profiles) != 2 {
		t.Fatalf("delete default: %d %+v", code, v.Profiles)
	}
}

// A fresh config.yaml's empty default profile gives way to the first
// profile added, which becomes active.
func TestSettingsFirstProfileReplacesAnEmptyDefault(t *testing.T) {
	withoutEnv(t)
	c := newConsole(t)
	var v settingsView
	if code := c.do("POST", "/api/settings/profiles", map[string]any{"name": "sub", "kind": "claude_code"}, &v); code != 200 || len(v.Profiles) != 1 || v.Active != "sub" || !v.Unmetered {
		t.Fatalf("first profile: %d %+v", code, v)
	}
}

// The connection test runs for the profile the page selected, on a fake
// local endpoint; the outcome shows in the list. A cook started with a
// provider pick uses that profile without changing active.
func TestSettingsTestAndCookUseThePickedProfile(t *testing.T) {
	withoutEnv(t)
	// The fake picks its step by the round in a cook's status message; the
	// connection test has none and gets a stock reply.
	server, err := harness.StartScript([]harness.ScriptStep{{Calls: []harness.ScriptCall{{Name: "ask_user", Args: map[string]any{"reason": "the task book leaves it open", "questions": []map[string]any{{
		"id": "first", "header": nil, "question": "Which daily first?", "options": []any{map[string]any{"label": "mail", "description": nil}, map[string]any{"label": "shop", "description": nil}}, "multi_select": false, "kind": nil}}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	c := newConsole(t)
	absent := filepath.ToSlash(filepath.Join(t.TempDir(), "codex-absent"))
	c.writeConfig("providers:\n  - name: sub\n    kind: codex\n    agent_path: " + absent + "\n  - name: fake\n    base_url: " + server.URL + "\n    model: fake-model\n    pricing: {input_usd_per_m: 1, output_usd_per_m: 2}\nactive: sub\n")
	if err := config.WriteKeyFile(filepath.Join(c.home, "keys", "fake"), "sk-fake"); err != nil {
		t.Fatal(err)
	}
	var tested map[string]any
	if code := c.do("POST", "/api/settings/test", map[string]any{"profile": "fake"}, &tested); code != 200 || tested["profile"] != "fake" || tested["model"] != "fake-model" || server.Requests() != 1 {
		t.Fatalf("test fake: %d %v", code, tested)
	}
	if code := c.do("POST", "/api/settings/test", map[string]any{}, &tested); code != 400 || !strings.Contains(tested["error"].(string), "agent_path") {
		t.Fatalf("test the active sub: %d %v", code, tested)
	}
	var v settingsView
	c.do("GET", "/api/settings", nil, &v)
	if f, s := c.profile(v, "fake").Tested, c.profile(v, "sub").Tested; f == nil || !f.OK || s == nil || s.OK || v.Active != "sub" {
		t.Fatalf("tested %+v %+v", f, s)
	}
	start := map[string]any{"name": "daily", "task": "Collect the mail.", "provider": "fake", "caps": map[string]any{"budget_usd": 1, "max_tool_calls": 5, "max_inputs": 0, "timeout_minutes": 5}}
	var e map[string]any
	if code := c.do("POST", "/api/cooks", map[string]any{"name": "daily", "task": "x", "provider": "nothing"}, &e); code != 400 || !strings.Contains(e["error"].(string), "nothing") {
		t.Fatalf("an unknown provider: %d %v", code, e)
	}
	var st buildStatus
	if code := c.do("POST", "/api/cooks", start, &st); code != 200 || st.Profile != "fake" || st.Model != "fake-model" {
		t.Fatalf("cook with fake: %d %+v", code, st)
	}
	waitFor(t, func() bool {
		var cur buildStatus
		c.do("GET", "/api/cooks/"+st.ID, nil, &cur)
		if cur.Ended != nil {
			t.Fatalf("the cook ended: %+v", cur)
		}
		return cur.Question != nil
	})
	if !strings.Contains(c.readConfig(), "active: sub") {
		t.Fatal("the pick changed active")
	}
	c.do("POST", "/api/cooks/"+st.ID+"/stop", nil, &st)
}
