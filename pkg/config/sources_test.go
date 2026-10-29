package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func envOf(m map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := m[name]
		return v, ok
	}
}

func TestPrecedenceAndSources(t *testing.T) {
	file := []byte("base_url: https://gateway.example/v1\nmodel: file-model\nllm_api: chat_completions\npricing:\n  input_usd_per_m: 0.5\n  output_usd_per_m: 1.5\nmaa_lib_path: /opt/maa\n")
	c, src, err := Parse(file, envOf(map[string]string{"ALICELOOP_MODEL": "env-model", "ALICELOOP_PRICE_OUTPUT_USD_PER_M": "2"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.BaseURL != "https://gateway.example/v1" || c.Model != "env-model" || c.LLMAPI != "chat_completions" || c.Pricing != (Pricing{0.5, 2}) || c.MAALibPath != "/opt/maa" {
		t.Fatalf("values %+v", c)
	}
	for key, want := range map[string]Source{
		"base_url": SourceFile, "model": SourceEnv, "llm_api": SourceFile, "reasoning_effort": SourceDefault,
		"pricing.input_usd_per_m": SourceFile, "pricing.output_usd_per_m": SourceEnv, "budget_usd": SourceDefault, "maa_lib_path": SourceFile,
	} {
		if got := src.Of(key); got != want {
			t.Errorf("%s: %s, want %s", key, got, want)
		}
	}
	if EnvVar("pricing.input_usd_per_m") != "ALICELOOP_PRICE_INPUT_USD_PER_M" || EnvVar("model") != "ALICELOOP_MODEL" {
		t.Fatal("environment variable names")
	}
	if _, src, err := Parse(nil, envOf(nil)); err != nil || len(src) != 0 {
		t.Fatalf("defaults: %v %v", src, err)
	}
}

func TestKeyFileFollowsPrecedence(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	if err := os.WriteFile(keyFile, []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file := []byte("api_key: inline\napi_key_file: " + filepath.ToSlash(keyFile) + "\n")
	c, src, err := Parse(file, envOf(nil))
	if err != nil || c.APIKey != "inline" || src[KeyFromFile] != "" {
		t.Fatalf("a tie keeps api_key: %q %v", c.APIKey, err)
	}
	c, src, err = Parse([]byte("api_key: inline\n"), envOf(map[string]string{"ALICELOOP_API_KEY_FILE": keyFile}))
	if err != nil || c.APIKey != "from-file" || src[KeyFromFile] != SourceEnv {
		t.Fatalf("the environment's key file beats the file's key: %q %v %v", c.APIKey, src, err)
	}
	c, _, err = Parse(file, envOf(map[string]string{"ALICELOOP_API_KEY": "env-key"}))
	if err != nil || c.APIKey != "env-key" {
		t.Fatalf("the environment's key: %q %v", c.APIKey, err)
	}
}

func TestAnyModelLoadsAndPricingIsValidated(t *testing.T) {
	for _, ok := range []string{
		"model: deepseek-chat\nllm_api: chat_completions\nbase_url: https://api.deepseek.com/v1\npricing: {input_usd_per_m: 0.27, output_usd_per_m: 1.1}",
		"model: qwen3:8b\nbase_url: http://127.0.0.1:11434/v1\nreasoning_effort: none",
		"model: gpt-6-luna\nllm_api: chat_completions",
	} {
		if _, _, err := Parse([]byte(ok), envOf(nil)); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"pricing: {input_usd_per_m: 1}", "pricing: {output_usd_per_m: 1}", "pricing: {input_usd_per_m: -1, output_usd_per_m: 1}",
		"pricing: {input_usd_per_m: 1, output_usd_per_m: 10001}", "pricing: {input_usd_per_m: .nan, output_usd_per_m: 1}", "pricing: 3",
	} {
		if _, _, err := Parse([]byte(bad), envOf(nil)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	_, _, err := Parse(nil, envOf(map[string]string{"ALICELOOP_PRICE_INPUT_USD_PER_M": "1"}))
	if err == nil || !strings.Contains(err.Error(), "ALICELOOP_PRICE_OUTPUT_USD_PER_M") {
		t.Fatalf("one price from the environment: %v", err)
	}
	if _, _, err := Parse(nil, envOf(map[string]string{"ALICELOOP_PRICE_INPUT_USD_PER_M": "cheap"})); err == nil {
		t.Fatal("accepted a non-numeric price")
	}
}

func TestApplyKeepsOtherKeys(t *testing.T) {
	file := []byte("# AliceLoop\nmaa_lib_path: /opt/maa # native\nmodel: old\npricing:\n  input_usd_per_m: 1\n  output_usd_per_m: 2\nadb_path: adb\n")
	out, err := Apply(file, []Change{{Key: "model", Value: "new"}, {Key: "base_url", Value: "http://127.0.0.1:8080/v1"}, {Key: "budget_usd", Value: 3.5}})
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{"# AliceLoop", "maa_lib_path: /opt/maa # native", "model: new", "adb_path: adb", "base_url: http://127.0.0.1:8080/v1", "budget_usd: 3.5", "input_usd_per_m: 1"} {
		if !strings.Contains(text, want) {
			t.Fatalf("%q missing from\n%s", want, text)
		}
	}
	if strings.Index(text, "maa_lib_path") > strings.Index(text, "model: new") {
		t.Fatalf("key order changed:\n%s", text)
	}
	out, err = Apply(out, []Change{{Key: "pricing.input_usd_per_m"}, {Key: "pricing.output_usd_per_m"}, {Key: "model"}})
	if err != nil || strings.Contains(string(out), "pricing") || strings.Contains(string(out), "model") {
		t.Fatalf("removal: %v\n%s", err, out)
	}
	c, src, err := Parse(out, envOf(nil))
	if err != nil || c.Model != "gpt-4o-mini" || src.Of("model") != SourceDefault || c.MAALibPath != "/opt/maa" || c.BudgetUSD != 3.5 {
		t.Fatalf("reparse: %+v %v", c, err)
	}
	out, err = Apply(nil, []Change{{Key: "pricing.input_usd_per_m", Value: 0.2}})
	if err != nil || !strings.Contains(string(out), "pricing:\n  input_usd_per_m: 0.2") {
		t.Fatalf("new nested key: %v\n%s", err, out)
	}
}
