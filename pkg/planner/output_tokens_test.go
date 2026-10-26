package planner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/clarify"
)

func TestCompileOutputLimitSurvivesClarificationRounds(t *testing.T) {
	for _, api := range []string{"responses", "chat/completions"} {
		for _, limit := range []int{0, 128} {
			t.Run(api+"/"+strconv.Itoa(limit), func(t *testing.T) {
				var calls atomic.Int32
				want := limit
				if want == 0 {
					want = DefaultCompileMaxOutputTokens
				}
				s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					raw, _ := io.ReadAll(r.Body)
					var body map[string]any
					if err := json.Unmarshal(raw, &body); err != nil {
						t.Error(err)
					}
					field := "max_output_tokens"
					if api == "chat/completions" {
						field = "max_tokens"
					}
					if body[field] != float64(want) {
						t.Errorf("wire %s=%v, want %d", field, body[field], want)
					}
					reply := `version: "1.0"
name: output-limit
target: {driver: sim}
choices:
  - id: done
    complete: true
    steps: [{action: wait, duration_ms: 1}]
`
					if calls.Add(1) == 1 {
						reply = askRound
					}
					reply = strictReply(t, raw, reply)
					if api == "responses" {
						_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": reply}}}}})
					} else {
						_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": reply}}}})
					}
				}))
				defer s.Close()
				p := Planner{BaseURL: s.URL, API: api, Model: "offline"}
				_, err := p.CompileWithOptions(context.Background(), "Compile a fixture.", CompileOptions{MaxOutputTokens: limit, Clarifier: clarify.Scripted{}})
				if err != nil || calls.Load() != 2 {
					t.Fatalf("calls=%d err=%v", calls.Load(), err)
				}
			})
		}
	}
}

func TestCompileInvalidOutputLimitDoesNotSend(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "unexpected request", 500)
	}))
	defer s.Close()
	for _, limit := range []int{-1, MaxCompileOutputTokens + 1} {
		_, err := (Planner{BaseURL: s.URL}).CompileWithOptions(context.Background(), "Task", CompileOptions{MaxOutputTokens: limit})
		if err == nil || !strings.Contains(err.Error(), "max output tokens") {
			t.Fatalf("limit %d: %v", limit, err)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("sent %d invalid requests", calls.Load())
	}
}
