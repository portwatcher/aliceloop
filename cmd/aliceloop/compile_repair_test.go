package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/config"
)

func TestCompileRejectsInvalidRepairLimitBeforeLedgerOrNetwork(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "unexpected request", 500)
	}))
	defer s.Close()
	for _, limit := range []string{"-1", "4", "1.5", "NaN", "9999999999999999999999999"} {
		t.Run(limit, func(t *testing.T) {
			dir := t.TempDir()
			ledger := filepath.Join(dir, "spend.json")
			err := compile(context.Background(), []string{"-i", "missing.txt", "-o", filepath.Join(dir, "out.yaml"), "--validation-repair-rounds", limit, "--budget-usd", "18", "--spend-ledger", ledger}, config.Config{BaseURL: s.URL, Model: "gpt-6-astra", LLMAPI: "responses"})
			if err == nil || !strings.Contains(err.Error(), "validation-repair-rounds") {
				t.Fatalf("limit %s: %v", limit, err)
			}
			if _, err := os.Stat(ledger); !os.IsNotExist(err) {
				t.Fatalf("invalid flag touched ledger: %v", err)
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatalf("sent %d invalid requests", calls.Load())
	}
}

func TestCompileRepairFlagOptInAndFailedOutputPreservation(t *testing.T) {
	for _, limit := range []string{"default", "0", "1", "3"} {
		t.Run(limit, func(t *testing.T) {
			var calls atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				var request struct {
					Input []map[string]any `json:"input"`
				}
				if err := json.Unmarshal(raw, &request); err != nil {
					t.Error(err)
				}
				reply := "version: ["
				if calls.Add(1) > 1 {
					reply = strictFixture(t, raw, compileTokensRecipe)
					if len(request.Input) != 4 || request.Input[2]["role"] != "assistant" || request.Input[2]["content"] != "version: [" {
						t.Errorf("CLI omitted actual invalid response: %+v", request.Input)
					}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": reply}}}}})
			}))
			defer s.Close()
			dir := t.TempDir()
			prompt, output := filepath.Join(dir, "task.txt"), filepath.Join(dir, "out.yaml")
			for path, data := range map[string]string{prompt: "Complete the fixture with every original safety guard.", output: "previous valid recipe"} {
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"-i", prompt, "-o", output, "--no-interactive"}
			if limit != "default" {
				args = append(args, "--validation-repair-rounds", limit)
			}
			err := compile(context.Background(), args, config.Config{BaseURL: s.URL, Model: "offline", LLMAPI: "responses", TimeoutSeconds: 2})
			wantSuccess := limit == "1" || limit == "3"
			wantCalls := int32(1)
			if wantSuccess {
				wantCalls = 2
			}
			if (err == nil) != wantSuccess || calls.Load() != wantCalls {
				t.Fatalf("calls=%d err=%v", calls.Load(), err)
			}
			data, readErr := os.ReadFile(output)
			if readErr != nil || !wantSuccess && string(data) != "previous valid recipe" || wantSuccess && !strings.Contains(string(data), "output-limit") {
				t.Fatalf("unexpected output %q: %v", data, readErr)
			}
		})
	}
}
