package config

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// Source is where a setting's effective value came from. The precedence,
// highest first, is a command flag (where the command has one), the
// ALICELOOP_* environment, ~/.aliceloop/config.yaml, then the default.
type Source string

const (
	SourceDefault Source = "default"
	SourceFile    Source = "file"
	SourceEnv     Source = "env"
	SourceFlag    Source = "flag"
)

func (s Source) rank() int {
	switch s {
	case SourceFlag:
		return 3
	case SourceEnv:
		return 2
	case SourceFile:
		return 1
	}
	return 0
}

// Sources maps a setting's YAML key to its source; a nested key is dotted
// ("pricing.input_usd_per_m"). A key that is absent has its default.
type Sources map[string]Source

// KeyFromFile is present in Sources when the effective API key was read
// from api_key_file; its value is that setting's source.
const KeyFromFile = "api_key<-api_key_file"

// Of is the source of key.
func (s Sources) Of(key string) Source {
	if v, ok := s[key]; ok {
		return v
	}
	return SourceDefault
}

// markFile records the keys the file sets, including the nested pricing.
func (s Sources) markFile(file []byte) error {
	var raw map[string]any
	if err := yaml.Unmarshal(file, &raw); err != nil {
		return err
	}
	for k, v := range raw {
		s[k] = SourceFile
		if k == "pricing" {
			nested, ok := v.(map[string]any)
			if !ok && v != nil {
				return fmt.Errorf("pricing must be a mapping")
			}
			for kk := range nested {
				s["pricing."+kk] = SourceFile
			}
		}
	}
	return nil
}

// envVars names the environment variable of each setting that has one.
var envVars = map[string]string{
	"active":                   "ALICELOOP_PROVIDER",
	"llm_provider":             "ALICELOOP_LLM_PROVIDER",
	"agent_path":               "ALICELOOP_AGENT_PATH",
	"agent_model":              "ALICELOOP_AGENT_MODEL",
	"api_key":                  "ALICELOOP_API_KEY",
	"api_key_file":             "ALICELOOP_API_KEY_FILE",
	"base_url":                 "ALICELOOP_BASE_URL",
	"model":                    "ALICELOOP_MODEL",
	"llm_api":                  "ALICELOOP_LLM_API",
	"reasoning_effort":         "ALICELOOP_REASONING_EFFORT",
	"pricing.input_usd_per_m":  "ALICELOOP_PRICE_INPUT_USD_PER_M",
	"pricing.output_usd_per_m": "ALICELOOP_PRICE_OUTPUT_USD_PER_M",
	"budget_usd":               "ALICELOOP_BUDGET_USD",
	"run_budget_usd":           "ALICELOOP_RUN_BUDGET_USD",
	"run_model_calls":          "ALICELOOP_RUN_MODEL_CALLS",
	"spend_ledger":             "ALICELOOP_SPEND_LEDGER",
	"decision_provider":        "ALICELOOP_DECISION_PROVIDER",
	"decision_model":           "ALICELOOP_DECISION_MODEL",
	"escalation":               "ALICELOOP_ESCALATION",
	"computer_use":             "ALICELOOP_COMPUTER_USE",
	"update_check":             "ALICELOOP_UPDATE_CHECK",
	"stop_hotkey":              "ALICELOOP_STOP_HOTKEY",
	"decision_timeout_ms":      "ALICELOOP_DECISION_TIMEOUT_MS",
	"jev_endpoint":             "ALICELOOP_JEV_ENDPOINT",
	"jev_api_key":              "ALICELOOP_JEV_API_KEY",
	"maa_lib_path":             "ALICELOOP_MAA_LIB_PATH",
	"maa_resource_path":        "ALICELOOP_MAA_RESOURCE_PATH",
	"adb_path":                 "ALICELOOP_ADB_PATH",
	"runtime_dir":              "ALICELOOP_RUNTIME_DIR",
	"model_python":             "ALICELOOP_MODEL_PYTHON",
}

// EnvVar is the environment variable that overrides key, or "".
func EnvVar(key string) string { return envVars[key] }
