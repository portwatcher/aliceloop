package transport

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func testFormat(description string) *Format {
	schema := fmt.Sprintf(`{"type":"object","properties":{"z":{"type":"string","description":%q},"a":{"type":"string"}},"required":["z","a"],"additionalProperties":false}`, description)
	return &Format{Name: "test_reply", Schema: json.RawMessage(schema)}
}

// TestSpendGuardBoundsStructuredOutputFields admits only strict json_schema
// or plain text formats on the API that defines them, and refuses every
// other shape before anything is sent.
func TestSpendGuardBoundsStructuredOutputFields(t *testing.T) {
	var calls atomic.Int32
	var last atomic.Value
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		last.Store(string(body))
		fmt.Fprint(w, `{"result":"ok"}`)
	}))
	defer s.Close()
	f := testFormat("first")
	schema := map[string]any{"type": "object"}
	for name, c := range map[string]struct {
		endpoint string
		field    string
		value    any
		ok       bool
	}{
		"responses format":         {"/responses", "text", f.responses(), true},
		"responses plain text":     {"/responses", "text", map[string]any{"format": map[string]any{"type": "text"}}, true},
		"chat format":              {"/chat/completions", "response_format", f.Chat(), true},
		"chat plain text":          {"/chat/completions", "response_format", map[string]any{"type": "text"}, true},
		"text on chat":             {"/chat/completions", "text", f.responses(), false},
		"response_format on resp":  {"/responses", "response_format", f.Chat(), false},
		"verbosity":                {"/responses", "text", map[string]any{"format": f.jsonSchema(), "verbosity": "high"}, false},
		"not strict":               {"/responses", "text", map[string]any{"format": map[string]any{"type": "json_schema", "name": "x", "schema": schema, "strict": false}}, false},
		"json_object":              {"/chat/completions", "response_format", map[string]any{"type": "json_object"}, false},
		"unknown format key":       {"/responses", "text", map[string]any{"format": map[string]any{"type": "json_schema", "name": "x", "schema": schema, "strict": true, "grammar": "x"}}, false},
		"bad name":                 {"/responses", "text", map[string]any{"format": map[string]any{"type": "json_schema", "name": "a b", "schema": schema, "strict": true}}, false},
		"schema not object":        {"/chat/completions", "response_format", map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "x", "schema": "{}", "strict": true}}, false},
		"chat extra wrapper field": {"/chat/completions", "response_format", map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "x", "schema": schema, "strict": true}, "extra": 1}, false},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, _ := guardedContext(t, 10)
			calls.Store(0)
			request := map[string]any{"model": "gpt-6-luna", "max_output_tokens": 100, "input": "hello", c.field: c.value}
			if c.endpoint == "/chat/completions" {
				request = map[string]any{"model": "gpt-6-luna", "max_tokens": 100, "messages": []any{}, c.field: c.value}
			}
			var out map[string]any
			err := Post(ctx, s.Client(), s.URL+c.endpoint, "", request, &out)
			if (err == nil) != c.ok || (calls.Load() == 1) != c.ok {
				t.Fatalf("ok=%v err=%v calls=%d", c.ok, err, calls.Load())
			}
		})
	}
	// Binding the default tier must not reorder the schema: models write
	// properties in schema order.
	ctx, _ := guardedContext(t, 10)
	var out map[string]any
	if err := Post(ctx, s.Client(), s.URL+"/responses", "", map[string]any{"model": "gpt-6-luna", "max_output_tokens": 100, "input": "hello", "text": f.responses()}, &out); err != nil {
		t.Fatal(err)
	}
	body := last.Load().(string)
	if !strings.Contains(body, `"properties":{"z":`) || !strings.Contains(body, `"service_tier":"default"`) {
		t.Fatalf("guard reordered the schema or lost the tier: %s", body)
	}
}

// TestSpendGuardPricesSchemaAsInput: the schema travels in the request, so
// a larger schema reserves more input tokens at the input rate.
func TestSpendGuardPricesSchemaAsInput(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"result":"ok"}`) // no usage: the reservation stays charged
	}))
	defer s.Close()
	charged := func(f *Format) float64 {
		ctx, g := guardedContext(t, 10)
		var out map[string]any
		if err := Post(ctx, s.Client(), s.URL+"/responses", "", map[string]any{"model": "gpt-6-luna", "max_output_tokens": 100, "input": "hello", "text": f.responses()}, &out); err != nil {
			t.Fatal(err)
		}
		snapshot, err := g.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return snapshot.ChargedUSD
	}
	small, large := charged(testFormat("short")), charged(testFormat(strings.Repeat("x", 100_000)))
	// gpt-6-luna input is 220 nano-USD per token, bounded by one token per byte.
	if growth := large - small; growth < 99_000*220e-9 || growth > 101_000*220e-9 {
		t.Fatalf("schema bytes not priced as input: small=%v large=%v", small, large)
	}
}
