package main

import (
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/config"
)

func TestDoctorLLMShowsSourcesWithoutCredentials(t *testing.T) {
	c, src, err := config.Parse([]byte("model: local-model\nbase_url: http://127.0.0.1:11434/v1\napi_key: sk-hidden\nbudget_usd: 2\n"),
		func(name string) (string, bool) {
			v, ok := map[string]string{"ALICELOOP_LLM_API": "chat_completions"}[name]
			return v, ok
		})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	doctorLLM(&out, c, src)
	text := out.String()
	for _, want := range []string{"model local-model (file)", "llm_api chat_completions (env)", "reasoning_effort (unset) (default)", "Set (file); hidden", "REFUSED", "ALICELOOP_PRICE_INPUT_USD_PER_M", "USD 2.00 (file)"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q missing from\n%s", want, text)
		}
	}
	if strings.Contains(text, "sk-hidden") {
		t.Fatal("doctor printed the key")
	}
	c.Pricing = config.Pricing{InputUSDPerM: 1, OutputUSDPerM: 2}
	out.Reset()
	doctorLLM(&out, c, src)
	if !strings.Contains(out.String(), "guard reserves $1.1 input, $2.2 output") {
		t.Fatalf("priced:\n%s", out.String())
	}
}
