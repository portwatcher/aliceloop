package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/spend"
)

func guardedContext(t *testing.T, budget float64) (context.Context, *spend.Guard) {
	t.Helper()
	g, err := spend.Open(filepath.Join(t.TempDir(), "spend.json"), budget)
	if err != nil {
		t.Fatal(err)
	}
	return WithSpendGuard(context.Background(), g), g
}

func TestSpendGuardRejectsBeforeSendingAndSettlesCompleteUsage(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["service_tier"] != "default" {
			t.Errorf("guard did not bind default pricing tier: %+v (%v)", body, err)
		}
		fmt.Fprint(w, `{"usage":{"input_tokens":100,"output_tokens":10},"result":"ok"}`)
	}))
	defer s.Close()
	request := map[string]any{"model": "gpt-6-astra", "input": "hello", "max_output_tokens": 100}
	ctx, g := guardedContext(t, .001)
	var out map[string]any
	if err := Post(ctx, s.Client(), s.URL+"/responses", "", request, &out); !errors.Is(err, spend.ErrBudget) {
		t.Fatalf("expected budget refusal, got %v", err)
	}
	if calls.Load() != 0 {
		t.Fatal("request sent before reservation")
	}
	snapshot, _ := g.Snapshot(ctx)
	if snapshot.Requests != 0 {
		t.Fatalf("refused request charged: %+v", snapshot)
	}
	ctx, g = guardedContext(t, 1)
	if err := Post(ctx, s.Client(), s.URL+"/responses", "", request, &out); err != nil {
		t.Fatal(err)
	}
	snapshot, err := g.Snapshot(ctx)
	if err != nil || snapshot.Pending != 0 || snapshot.Requests != 1 || snapshot.ChargedUSD != .003025 {
		t.Fatalf("snapshot %+v: %v", snapshot, err)
	}
}

func TestSpendGuardRejectsUnpricedOrigins(t *testing.T) {
	ctx, g := guardedContext(t, 18)
	request := []byte(`{"model":"gpt-6-luna"}`)
	for _, endpoint := range []string{
		"http://api.openai.com/v1/decisions",
		"https://api.openai.com:444/v1/decisions",
		"https://api.openai.com.example.invalid/v1/decisions",
		"https://example.invalid/v1/decisions",
		"https://api.openai.com/v1/decisions?stored_context=abc",
	} {
		if _, err := reserveRequest(ctx, endpoint, request); err == nil {
			t.Fatalf("unpriced origin accepted: %s", endpoint)
		}
	}
	s, err := g.Snapshot(ctx)
	if err != nil || s.Requests != 0 {
		t.Fatalf("invalid origin charged: %+v %v", s, err)
	}
	if _, err = reserveRequest(ctx, "https://api.openai.com:443/v1/decisions", request); err != nil {
		t.Fatal(err)
	}
}

func TestSpendGuardKeepsMissingUsageTimeoutAndCancellation(t *testing.T) {
	for _, mode := range []string{"missing", "partial", "null", "negative", "timeout", "cancel", "http_error"} {
		t.Run(mode, func(t *testing.T) {
			ctx, g := guardedContext(t, 1)
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch mode {
				case "missing":
					fmt.Fprint(w, `{"ok":true}`)
				case "partial":
					fmt.Fprint(w, `{"usage":{"input_tokens":1}}`)
				case "null":
					fmt.Fprint(w, `{"usage":{"input_tokens":null,"output_tokens":0}}`)
				case "negative":
					fmt.Fprint(w, `{"usage":{"input_tokens":-1,"output_tokens":0}}`)
				case "timeout":
					time.Sleep(60 * time.Millisecond)
				case "cancel":
					cancel()
					time.Sleep(60 * time.Millisecond)
				case "http_error":
					w.WriteHeader(429)
				}
			}))
			defer s.Close()
			client := s.Client()
			if mode == "timeout" {
				client.Timeout = 10 * time.Millisecond
			}
			var out any
			_ = Post(ctx, client, s.URL+"/responses", "", map[string]any{"model": "gpt-6-astra", "input": "hi", "max_output_tokens": 10}, &out)
			snapshot, err := g.Snapshot(context.Background())
			if err != nil || snapshot.Pending != 1 || snapshot.Requests != 1 || snapshot.ChargedUSD <= .02 {
				t.Fatalf("snapshot %+v: %v", snapshot, err)
			}
		})
	}
}

func TestSpendGuardRejectsUnboundedRequestsAndPaidRedirects(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Redirect(w, r, "/responses", http.StatusTemporaryRedirect)
	}))
	defer s.Close()
	tests := []map[string]any{
		{"model": "unknown", "max_output_tokens": 10},
		{"model": "gpt-6-astra"},
		{"model": "gpt-6-astra", "max_output_tokens": 10, "service_tier": "priority"},
		{"model": "gpt-6-astra", "max_output_tokens": 10, "previous_response_id": "resp_hidden"},
		{"model": "gpt-6-astra", "max_output_tokens": 10, "tools": []any{map[string]string{"type": "web_search"}}},
		{"model": "gpt-6-astra", "max_output_tokens": 10, "tools": []any{map[string]string{"type": "web_search"}}, "max_tool_calls": 3},
		{"model": "gpt-6-astra", "max_output_tokens": 10, "input": []any{map[string]string{"type": "input_image", "image_url": "https://example.invalid/image.png"}}},
		{"model": "gpt-6-astra", "max_output_tokens": 10, "input": []any{map[string]string{"type": "input_image", "image_url": "data:image/png;base64,AA=="}}},
	}
	ctx, g := guardedContext(t, 18)
	for _, request := range tests {
		var out any
		if err := Post(ctx, s.Client(), s.URL+"/responses", "", request, &out); err == nil {
			t.Fatalf("accepted unbounded request: %+v", request)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("sent %d unbounded requests", calls.Load())
	}
	var out any
	err := Post(ctx, s.Client(), s.URL+"/responses", "", map[string]any{"model": "gpt-6-astra", "max_output_tokens": 10}, &out)
	if err == nil || !strings.Contains(err.Error(), "307") || calls.Load() != 1 {
		t.Fatalf("redirect followed: %v (%d calls)", err, calls.Load())
	}
	snapshot, _ := g.Snapshot(ctx)
	if snapshot.Requests != 1 || snapshot.Pending != 1 {
		t.Fatalf("snapshot: %+v", snapshot)
	}
}

func TestSpendGuardChatUsageAndWebSearchFee(t *testing.T) {
	for _, api := range []string{"chat/completions", "responses", "decisions"} {
		t.Run(api, func(t *testing.T) {
			ctx, g := guardedContext(t, 10)
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if api == "chat/completions" {
					fmt.Fprint(w, `{"usage":{"prompt_tokens":100,"completion_tokens":0}}`)
					return
				}
				result := map[string]any{"usage": map[string]int{"input_tokens": 100, "output_tokens": 0}}
				if api == "responses" {
					result["output"] = []any{map[string]string{"type": "web_search_call"}}
				}
				_ = json.NewEncoder(w).Encode(result)
			}))
			defer s.Close()
			request := map[string]any{"model": "gpt-6-luna"}
			if api == "chat/completions" {
				request["max_tokens"] = 1
			}
			if api == "responses" {
				request["max_output_tokens"] = 1
				request["tools"] = []any{map[string]string{"type": "web_search"}}
				request["max_tool_calls"] = 1
			}
			var out any
			if err := Post(ctx, s.Client(), s.URL+"/"+api, "", request, &out); err != nil {
				t.Fatal(err)
			}
			snapshot, err := g.Snapshot(ctx)
			want := .000022
			if api == "responses" {
				want += .011
			}
			if err != nil || snapshot.Pending != 0 || math.Abs(snapshot.ChargedUSD-want) > 1e-12 {
				t.Fatalf("snapshot %+v; want %f: %v", snapshot, want, err)
			}
		})
	}
}

// Any OpenAI-compatible model passes the guard once it has a configured
// price at its endpoint's origin, and is refused before sending without.
func TestSpendGuardPricesAConfiguredModel(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"usage":{"prompt_tokens":100,"completion_tokens":10},"choices":[]}`)
	}))
	defer s.Close()
	request := map[string]any{"model": "local-model", "messages": []any{}, "max_tokens": 100}
	ctx, _ := guardedContext(t, 1)
	var out map[string]any
	if err := Post(ctx, s.Client(), s.URL+"/v1/chat/completions", "", request, &out); err == nil || !strings.Contains(err.Error(), "pricing.input_usd_per_m") || calls.Load() != 0 {
		t.Fatalf("unpriced model: %v (%d sent)", err, calls.Load())
	}
	u, _ := url.Parse(s.URL)
	g, err := spend.Open(filepath.Join(t.TempDir(), "spend.json"), 1, spend.Rate{Model: "local-model", Origin: spend.Origin(u), InputUSDPerM: 10, OutputUSDPerM: 100})
	if err != nil {
		t.Fatal(err)
	}
	ctx = WithSpendGuard(context.Background(), g)
	if err := Post(ctx, s.Client(), s.URL+"/v1/chat/completions", "", request, &out); err != nil || calls.Load() != 1 {
		t.Fatalf("priced model: %v", err)
	}
	if snap, err := g.Snapshot(ctx); err != nil || snap.Pending != 0 || math.Abs(snap.ChargedUSD-0.0022) > 1e-12 {
		t.Fatalf("settled at the configured price: %+v %v", snap, err)
	}
}
