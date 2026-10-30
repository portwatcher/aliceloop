package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/config"
)

// profilesHome is a home whose config.yaml holds an api profile and a
// codex profile whose CLI cannot be found, with codex active.
func profilesHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, entry := range os.Environ() {
		name := strings.SplitN(entry, "=", 2)[0]
		if strings.HasPrefix(name, "ALICELOOP_") {
			value := os.Getenv(name)
			os.Unsetenv(name)
			t.Cleanup(func() { os.Setenv(name, value) })
		}
	}
	absent := filepath.ToSlash(filepath.Join(home, "codex-absent"))
	file := "providers:\n  - name: gateway\n    base_url: http://127.0.0.1:9/v1\n    model: local-model\n    pricing: {input_usd_per_m: 1, output_usd_per_m: 2}\n" +
		"  - name: sub\n    kind: codex\n    agent_path: " + absent + "\n    agent_model: gpt-6-astra\nactive: sub\n"
	if err := os.MkdirAll(config.HomeDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.Path(), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestProviderFlagPicksAProfileForOneInvocation(t *testing.T) {
	profilesHome(t)
	for _, tc := range []struct {
		args []string
		want string
		src  config.Source
	}{
		{[]string{"doctor"}, "sub", config.SourceFile},
		{[]string{"doctor", "--provider", "gateway"}, "sub", config.SourceFile},
		{[]string{"cook", "dir", "--provider", "gateway", "--prompt", "x"}, "gateway", config.SourceFlag},
		{[]string{"cook", "--provider=gateway", "dir"}, "gateway", config.SourceFlag},
		{[]string{"run", "game", "recipe", "-provider", "gateway"}, "gateway", config.SourceFlag},
		{[]string{"run", "game", "recipe", "--", "--provider", "gateway"}, "sub", config.SourceFile},
	} {
		c, src, err := loadConfig(tc.args)
		if err != nil || c.Profile != tc.want || src.Of("active") != tc.src {
			t.Errorf("%v: profile %q (%s), %v", tc.args, c.Profile, src.Of("active"), err)
		}
	}
	c, _, _ := loadConfig([]string{"cook", "--provider", "gateway"})
	if c.AgentProvider() || c.Model != "local-model" || c.BaseURL != "http://127.0.0.1:9/v1" {
		t.Fatalf("gateway fields: %+v", c)
	}
	// Run's flag set takes --provider too.
	if o, err := parseRun([]string{"game", "recipe", "--provider", "gateway"}); err != nil || o.provider != "gateway" {
		t.Fatalf("parseRun: %+v %v", o, err)
	}
	for _, args := range [][]string{
		{"cook", t.TempDir(), "--provider", "nothing", "--prompt", "x"},
		{"run", "game", "recipe", "--provider", "nothing"},
	} {
		err := execute(context.Background(), args)
		if err == nil || !strings.Contains(err.Error(), `--provider names "nothing"`) || !strings.Contains(err.Error(), "gateway, sub") {
			t.Fatalf("%v: %v", args, err)
		}
	}
	// The active codex profile's missing CLI stops a cook before anything
	// starts; that is the profile the cook used.
	err := execute(context.Background(), []string{"cook", t.TempDir(), "--prompt", "Collect the mail."})
	if err == nil || !strings.Contains(err.Error(), "agent_path") {
		t.Fatalf("cook with sub: %v", err)
	}
}

// doctor names the profile in use and every other one, one line each,
// without a key or a CLI start.
func TestDoctorListsTheProfiles(t *testing.T) {
	profilesHome(t)
	if err := config.WriteKeyFile(filepath.Join(config.KeysDir(), "gateway"), "sk-doctor-hidden"); err != nil {
		t.Fatal(err)
	}
	c, src, err := loadConfig([]string{"doctor"})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	doctorLLM(&out, c, src)
	text := out.String()
	for _, want := range []string{"Provider\tINFO\tprofile sub in use (active in config.yaml)", "Profile\tINFO\tgateway: api, model local-model @ http://127.0.0.1:9/v1; key file present\n",
		"llm_provider codex (file)", "Agent CLI\tMISSING\t"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q missing from\n%s", want, text)
		}
	}
	if strings.Count(text, "Profile\t") != 1 || strings.Contains(text, "sk-doctor-hidden") {
		t.Fatalf("profile lines:\n%s", text)
	}
	c, src, _ = loadConfig([]string{"cook", "--provider", "gateway"})
	out.Reset()
	doctorLLM(&out, c, src)
	if text = out.String(); !strings.Contains(text, "profile gateway in use (--provider)") || !strings.Contains(text, "Profile\tINFO\tsub: codex, model gpt-6-astra; login on disk: ") ||
		!strings.Contains(text, "Set from api_key_file") || strings.Contains(text, "sk-doctor-hidden") {
		t.Fatalf("gateway:\n%s", text)
	}
	// Flat settings are the profile default.
	flat, fsrc, _ := config.Parse([]byte("model: m\n"), func(string) (string, bool) { return "", false })
	out.Reset()
	doctorLLM(&out, flat, fsrc)
	if !strings.Contains(out.String(), "profile default in use (the flat settings; no providers list)") || strings.Contains(out.String(), "Profile\t") {
		t.Fatalf("flat:\n%s", out.String())
	}
}
