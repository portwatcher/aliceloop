package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/planner"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

const compileTokensRecipe = `version: "1.0"
name: output-limit
target: {driver: sim}
choices:
  - id: done
    complete: true
    steps: [{action: wait, duration_ms: 1}]
`

// strictFixture answers a compile request with a YAML recipe fixture in the
// strict reply form the request's schema asks for.
func strictFixture(t *testing.T, request []byte, yamlRecipe string) string {
	t.Helper()
	r, err := recipe.Parse([]byte(yamlRecipe))
	if err != nil {
		t.Fatal(err)
	}
	reply, err := planner.StrictReply(request, planner.Compilation{Recipe: r})
	if err != nil {
		t.Fatal(err)
	}
	return string(reply)
}

func TestCompileRejectsInvalidOutputLimitBeforeLedgerOrNetwork(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "unexpected request", 500)
	}))
	defer s.Close()
	for _, limit := range []string{"0", "-1", "131073", "1.5", "NaN", "9999999999999999999999999"} {
		t.Run(limit, func(t *testing.T) {
			dir := t.TempDir()
			ledger := filepath.Join(dir, "spend.json")
			err := compile(context.Background(), []string{"-i", "does-not-exist", "-o", filepath.Join(dir, "out.yaml"), "--max-output-tokens", limit, "--budget-usd", "18", "--spend-ledger", ledger}, config.Config{BaseURL: s.URL, Model: "gpt-6-astra", LLMAPI: "responses"})
			if err == nil || !strings.Contains(err.Error(), "max-output-tokens") {
				t.Fatalf("limit %s: %v", limit, err)
			}
			if _, err := os.Stat(ledger); !os.IsNotExist(err) {
				t.Fatalf("invalid argument touched ledger: %v", err)
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatalf("sent %d invalid requests", calls.Load())
	}
}

func TestCompileOutputLimitWireAndPersistentReservation(t *testing.T) {
	for _, api := range []string{"responses", "chat/completions"} {
		for _, limit := range []int{0, 1, 256, planner.MaxCompileOutputTokens} {
			t.Run(api+"/"+strconv.Itoa(limit), func(t *testing.T) {
				requests := make(chan []byte, 1)
				s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
					}
					requests <- body
					if r.URL.Path != "/"+api {
						t.Errorf("path %s", r.URL.Path)
					}
					if api == "responses" {
						_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": strictFixture(t, body, compileTokensRecipe)}}}}})
					} else {
						_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": strictFixture(t, body, compileTokensRecipe)}}}})
					}
					// Missing usage must retain the full reservation in the ledger.
				}))
				defer s.Close()
				dir := t.TempDir()
				prompt, output, ledger := filepath.Join(dir, "task.txt"), filepath.Join(dir, "out.yaml"), filepath.Join(dir, "spend.json")
				if err := os.WriteFile(prompt, []byte("Finish the offline fixture."), 0600); err != nil {
					t.Fatal(err)
				}
				args := []string{"-i", prompt, "-o", output, "--no-interactive", "--budget-usd", "18", "--spend-ledger", ledger}
				want := planner.DefaultCompileMaxOutputTokens
				if limit != 0 {
					args = append(args, "--max-output-tokens", strconv.Itoa(limit))
					want = limit
				}
				if err := compile(context.Background(), args, config.Config{BaseURL: s.URL, Model: "gpt-6-astra", LLMAPI: api, TimeoutSeconds: 2}); err != nil {
					t.Fatal(err)
				}
				body := <-requests
				var wire map[string]any
				if err := json.Unmarshal(body, &wire); err != nil {
					t.Fatal(err)
				}
				field := "max_output_tokens"
				if api == "chat/completions" {
					field = "max_tokens"
				}
				if wire[field] != float64(want) {
					t.Fatalf("wire cap %v, want %d", wire[field], want)
				}
				guard, err := spend.Open(ledger, 18)
				if err != nil {
					t.Fatal(err)
				}
				actual, err := guard.Snapshot(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				reference, err := spend.Open(filepath.Join(dir, "reference.json"), 18)
				if err != nil {
					t.Fatal(err)
				}
				// Use the actual wire bytes and explicit requested limit, independently
				// reserving with the unchanged production pricing implementation.
				if _, err := reference.Reserve(context.Background(), spend.Request{Model: "gpt-6-astra", Endpoint: api, InputTokens: int64(len(body)) + 1024, OutputTokens: int64(want)}); err != nil {
					t.Fatal(err)
				}
				expected, err := reference.Snapshot(context.Background())
				if err != nil || actual.ChargedUSD != expected.ChargedUSD || actual.Pending != 1 || actual.Requests != 1 {
					t.Fatalf("ledger=%+v expected=%+v err=%v", actual, expected, err)
				}
			})
		}
	}
}

func TestCompileOutputLimitRejectsValidPrefixMarkedTruncated(t *testing.T) {
	for _, api := range []string{"responses", "chat/completions"} {
		t.Run(api, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if api == "responses" {
					_ = json.NewEncoder(w).Encode(map[string]any{"status": "incomplete", "output": []any{map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": compileTokensRecipe}}}}})
				} else {
					_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "length", "message": map[string]string{"content": compileTokensRecipe}}}})
				}
			}))
			defer s.Close()
			dir := t.TempDir()
			prompt, output := filepath.Join(dir, "task.txt"), filepath.Join(dir, "out.yaml")
			for path, content := range map[string]string{prompt: "Compile a safe task.", output: "preserve previous recipe"} {
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			err := compile(context.Background(), []string{"-i", prompt, "-o", output, "--no-interactive", "--max-output-tokens", "128"}, config.Config{BaseURL: s.URL, Model: "offline", LLMAPI: api, TimeoutSeconds: 2})
			if err == nil || !strings.Contains(err.Error(), "truncated") && !strings.Contains(err.Error(), "did not complete") {
				t.Fatalf("accepted valid but truncated prefix: %v", err)
			}
			body, err := os.ReadFile(output)
			if err != nil || string(body) != "preserve previous recipe" {
				t.Fatalf("truncation overwrote output: %q %v", body, err)
			}
		})
	}
}
