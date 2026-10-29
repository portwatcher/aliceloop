package spend

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfiguredRatePricesOnlyItsModelAndOrigin(t *testing.T) {
	gateway := "https://gateway.example"
	rate := Rate{Model: "deepseek-chat", Origin: gateway, InputUSDPerM: 0.5, OutputUSDPerM: 1.5}
	r := Request{Model: "deepseek-chat", Endpoint: "chat/completions", Origin: gateway, InputTokens: 1000, OutputTokens: 100}
	_, err := pricing(r, nil)
	if err == nil || !strings.Contains(err.Error(), "pricing.input_usd_per_m") || !strings.Contains(err.Error(), "ALICELOOP_PRICE_OUTPUT_USD_PER_M") {
		t.Fatalf("an unknown model without a price: %v", err)
	}
	p, err := pricing(r, []Rate{rate})
	if err != nil || p.input != 550 || p.output != 1650 || p.search != 0 {
		t.Fatalf("configured price plus 10%%: %+v %v", p, err)
	}
	for _, other := range []Request{
		{Model: "deepseek-chat", Endpoint: "responses", Origin: "https://elsewhere.example"},
		{Model: "deepseek-reasoner", Endpoint: "responses", Origin: gateway},
		{Model: "deepseek-chat", Endpoint: "decisions", Origin: gateway},
		{Model: "deepseek-chat", Endpoint: "responses", Origin: gateway, WebSearchCalls: 1},
	} {
		if _, err := pricing(other, []Rate{rate}); err == nil {
			t.Errorf("priced %+v", other)
		}
	}
}

func TestBuiltinPricesHoldOnlyAtTheirOrigins(t *testing.T) {
	astra := Request{Model: "gpt-6-astra", Endpoint: "responses", Origin: "https://gateway.example"}
	if _, err := pricing(astra, nil); err == nil {
		t.Fatal("OpenAI's price applied to a gateway")
	}
	cheap := Rate{Model: "gpt-6-astra", Origin: "https://gateway.example", InputUSDPerM: 1, OutputUSDPerM: 1}
	if p, err := pricing(astra, []Rate{cheap}); err != nil || p.input != 1100 {
		t.Fatalf("a gateway's own price: %+v %v", p, err)
	}
	for _, origin := range []string{"https://api.openai.com", "http://127.0.0.1:8080", "http://[::1]:9", ""} {
		astra.Origin = origin
		if p, err := pricing(astra, nil); err != nil || p.input != 22_000 {
			t.Errorf("%q: %+v %v", origin, p, err)
		}
	}
	// Both apply: each component takes the higher price.
	astra.Origin = "https://api.openai.com"
	cheap.Origin, cheap.OutputUSDPerM = astra.Origin, 100
	if p, err := pricing(astra, []Rate{cheap}); err != nil || p.input != 22_000 || p.output != 110_000 || p.search != 11_000_000 {
		t.Fatalf("the higher of both: %+v %v", p, err)
	}
}

func TestOpenRefusesInvalidRatesAndReservesAtTheRate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spend.json")
	for _, bad := range []Rate{
		{Model: "m", Origin: "https://x.example", InputUSDPerM: 0, OutputUSDPerM: 1},
		{Model: "m", Origin: "https://x.example", InputUSDPerM: 1, OutputUSDPerM: 20000},
		{Model: "", Origin: "https://x.example", InputUSDPerM: 1, OutputUSDPerM: 1},
	} {
		if _, err := Open(path, 1, bad); err == nil {
			t.Errorf("opened with %+v", bad)
		}
	}
	rate := Rate{Model: "local", Origin: "http://127.0.0.1:11434", InputUSDPerM: 1, OutputUSDPerM: 2}
	g, err := Open(path, 1, rate)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := g.Reserve(context.Background(), Request{Model: "local", Endpoint: "chat/completions", Origin: rate.Origin, InputTokens: 10_000, OutputTokens: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := g.Snapshot(context.Background()); s.ChargedUSD != 0.0132 {
		t.Fatalf("reservation %+v", s)
	}
	if err := ticket.Settle(5000, 100, 0); err != nil {
		t.Fatal(err)
	}
	if s, _ := g.Snapshot(context.Background()); s.ChargedUSD != 0.00572 {
		t.Fatalf("settled %+v", s)
	}
	// A guard without the rate, on the same ledger, refuses the model.
	plain, err := Open(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plain.Reserve(context.Background(), Request{Model: "local", Endpoint: "chat/completions", Origin: rate.Origin, InputTokens: 1}); err == nil {
		t.Fatal("a guard without the rate priced the model")
	}
}

func TestOriginAndQuote(t *testing.T) {
	for raw, want := range map[string]string{
		"https://API.OpenAI.com:443/v1": "https://api.openai.com",
		"http://localhost:80/v1":        "http://localhost",
		"http://127.0.0.1:8080/v1":      "http://127.0.0.1:8080",
		"http://[::1]:9/":               "http://[::1]:9",
	} {
		u, _ := url.Parse(raw)
		if got := Origin(u); got != want {
			t.Errorf("%s: %s", raw, got)
		}
	}
	if in, out, err := Quote("gpt-6-luna", "https://api.openai.com", nil); err != nil || in != 0.22 || out != 0.825 {
		t.Fatalf("built-in quote %v %v %v", in, out, err)
	}
	if _, _, err := Quote("other", "https://api.openai.com", nil); err == nil {
		t.Fatal("quoted an unknown model")
	}
	if !Builtin("gpt-6-astra") || Builtin("other") {
		t.Fatal("Builtin")
	}
}
