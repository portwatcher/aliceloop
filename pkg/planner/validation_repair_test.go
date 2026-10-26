package planner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

const repairValidRecipe = `version: "1.0"
name: repair_fixture
target: {driver: sim}
perception:
  rois:
    screen: {type: screen_text, rect: [0, 0, 1, 1]}
choices:
  - id: done
    when: {roi: screen, contains: Ready}
    complete: true
    steps: [{action: wait, duration_ms: 1}]
`

type repairHTTP struct {
	t        *testing.T
	api      string
	replies  []string
	finish   string
	mu       sync.Mutex
	requests []map[string]any
	// sent holds the strict replies actually served, after strictReply.
	sent []string
}

func (f *repairHTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		f.t.Error(err)
	}
	f.mu.Lock()
	i := min(len(f.requests), len(f.replies)-1)
	f.requests = append(f.requests, body)
	reply := strictReply(f.t, raw, f.replies[i])
	f.sent = append(f.sent, reply)
	f.mu.Unlock()
	if f.api == "responses" {
		_ = json.NewEncoder(w).Encode(map[string]any{"status": f.finish, "output": []any{textItem(reply)}})
	} else {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": f.finish, "message": map[string]string{"content": reply}}}})
	}
}

func (f *repairHTTP) snapshot() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.requests...)
}

func repairMessages(request map[string]any, api string) []any {
	field := "messages"
	if api == "responses" {
		field = "input"
	}
	return request[field].([]any)
}

func completedRepairServer(t *testing.T, api string, replies ...string) (*repairHTTP, *httptest.Server) {
	t.Helper()
	finish := "stop"
	if api == "responses" {
		finish = "completed"
	}
	f := &repairHTTP{t: t, api: api, replies: replies, finish: finish}
	s := httptest.NewServer(f)
	t.Cleanup(s.Close)
	return f, s
}

func TestCompileValidationRepairPreservesActualContextAndValidator(t *testing.T) {
	for _, api := range []string{"responses", "chat/completions"} {
		t.Run(api, func(t *testing.T) {
			bad := []string{"```yaml\nversion: [\n```", strings.Replace(repairValidRecipe, "action: wait", "action: imaginary", 1)}
			f, s := completedRepairServer(t, api, bad[0], bad[1], repairValidRecipe)
			prompt := "Preserve all safety guards and the complete Ready observation. Never send input while unknown."
			r, err := (Planner{BaseURL: s.URL, API: api, Model: "offline"}).CompileWithOptions(context.Background(), prompt, CompileOptions{ValidationRepairRounds: 2, MaxOutputTokens: 1234})
			if err != nil || r == nil || r.Choices[0].When.Contains != "Ready" {
				t.Fatalf("recipe=%+v err=%v", r, err)
			}
			requests := f.snapshot()
			if len(requests) != 3 {
				t.Fatalf("requests=%d", len(requests))
			}
			original := repairMessages(requests[0], api)
			for i, request := range requests {
				messages := repairMessages(request, api)
				if len(messages) != 2+i*2 || !reflect.DeepEqual(messages[:2], original) || messages[1].(map[string]any)["content"] != prompt {
					t.Fatalf("lost original context at round %d: %+v", i, messages)
				}
				field := "max_tokens"
				if api == "responses" {
					field = "max_output_tokens"
				}
				if request[field] != float64(1234) || request["model"] != "offline" {
					t.Fatalf("changed model/output cap: %+v", request)
				}
				for j := 0; j < i; j++ {
					assistant := messages[2+j*2].(map[string]any)
					feedback := messages[3+j*2].(map[string]any)["content"].(string)
					validation := schemaDiagnostic(t, false, f.sent[j])
					if assistant["role"] != "assistant" || assistant["content"] != f.sent[j] || !strings.Contains(feedback, "Exact validator error:\n"+validation) || !strings.Contains(feedback, "every safety guard") {
						t.Fatalf("lost actual invalid output/error at round %d: %v %s", j, assistant, feedback)
					}
				}
			}
		})
	}
}

func TestCompileValidationRepairDefaultAndHardLimit(t *testing.T) {
	for limit := 0; limit <= MaxValidationRepairRounds; limit++ {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			f, s := completedRepairServer(t, "responses", "version: [")
			_, err := (Planner{BaseURL: s.URL, API: "responses"}).CompileWithOptions(context.Background(), "Task", CompileOptions{ValidationRepairRounds: limit})
			if err == nil || len(f.snapshot()) != limit+1 || !strings.Contains(err.Error(), "violates the output schema") {
				t.Fatalf("requests=%d error=%v", len(f.snapshot()), err)
			}
		})
	}
	for _, limit := range []int{-1, 4} {
		f, s := completedRepairServer(t, "responses", repairValidRecipe)
		_, err := (Planner{BaseURL: s.URL, API: "responses"}).CompileWithOptions(context.Background(), "Task", CompileOptions{ValidationRepairRounds: limit})
		if err == nil || len(f.snapshot()) != 0 {
			t.Fatalf("invalid limit=%d sent %d requests: %v", limit, len(f.snapshot()), err)
		}
	}
}

func TestCompileValidationRepairPatchKeepsOriginalBase(t *testing.T) {
	base, err := recipe.Parse([]byte(repairValidRecipe))
	if err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(base)
	bad := "choices: [{id: done, complete: true, steps: [{action: imaginary}]}]"
	f, s := completedRepairServer(t, "responses", bad, "knowledge: {game_rules: Preserve the original current guard.}")
	r, err := (Planner{BaseURL: s.URL, API: "responses"}).CompileWithOptions(context.Background(), "Add a safety note; preserve all guards.", CompileOptions{BaseRecipe: base, ValidationRepairRounds: 1})
	after, _ := json.Marshal(base)
	if err != nil || r == nil || !reflect.DeepEqual(r.Choices, base.Choices) || string(before) != string(after) {
		t.Fatalf("base mutated or unsafe result: result=%+v error=%v", r, err)
	}
	messages := repairMessages(f.snapshot()[1], "responses")
	validation := schemaDiagnostic(t, true, f.sent[0])
	feedback := messages[len(messages)-1].(map[string]any)["content"].(string)
	if !strings.Contains(feedback, validation) || !strings.Contains(feedback, "original validated base") || messages[len(messages)-2].(map[string]any)["content"] != f.sent[0] {
		t.Fatalf("lost patch repair context: %s", feedback)
	}
}

type repairClarifier struct{ rounds []int }

func (c *repairClarifier) Ask(_ context.Context, request clarify.Request) ([]clarify.Answer, error) {
	c.rounds = append(c.rounds, request.Round)
	return []clarify.Answer{{ID: "sprint", Selected: []string{"RMB"}}}, nil
}

func TestCompileValidationRepairAndQuestionBudgetsAreIndependent(t *testing.T) {
	for _, mode := range []string{"success", "repair exhausted", "questions exhausted"} {
		t.Run(mode, func(t *testing.T) {
			replies := []string{"version: [", askRound, "version: [", askRound, repairValidRecipe}
			limit, questions, wantRequests, wantAsks := 2, 2, 5, 2
			if mode == "repair exhausted" {
				limit, wantRequests, wantAsks = 1, 3, 1
			}
			if mode == "questions exhausted" {
				questions, wantRequests, wantAsks = 1, 4, 1
			}
			f, s := completedRepairServer(t, "responses", replies...)
			ask := &repairClarifier{}
			_, err := (Planner{BaseURL: s.URL, API: "responses"}).CompileWithOptions(context.Background(), "Task", CompileOptions{ValidationRepairRounds: limit, MaxRounds: questions, Clarifier: ask})
			if len(f.snapshot()) != wantRequests || len(ask.rounds) != wantAsks || (err == nil) != (mode == "success") {
				t.Fatalf("requests=%d asks=%v err=%v", len(f.snapshot()), ask.rounds, err)
			}
			for i, round := range ask.rounds {
				if round != i+1 {
					t.Fatalf("repair consumed a clarification round: %v", ask.rounds)
				}
			}
			last, _ := json.Marshal(f.snapshot()[len(f.snapshot())-1])
			if !strings.Contains(string(last), "RMB") {
				t.Fatal("repair lost clarification answer")
			}
		})
	}
}

func TestCompileValidationRepairNeverRetriesNonValidationFailures(t *testing.T) {
	for _, mode := range []string{"http", "json", "timeout", "cancel", "incomplete", "length", "filter", "missing finish"} {
		t.Run(mode, func(t *testing.T) {
			api, finish, reply := "responses", "completed", "version: ["
			switch mode {
			case "incomplete":
				finish = "incomplete"
			case "length", "filter", "missing finish":
				api, finish = "chat/completions", map[string]string{"length": "length", "filter": "content_filter"}[mode]
			}
			f := &repairHTTP{t: t, api: api, finish: finish, replies: []string{reply}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var mu sync.Mutex
			calls := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				calls++
				mu.Unlock()
				switch mode {
				case "http":
					http.Error(w, "service failure", http.StatusServiceUnavailable)
				case "json":
					_, _ = w.Write([]byte("not JSON"))
				case "timeout", "cancel":
					if mode == "cancel" {
						cancel()
					}
					select {
					case <-r.Context().Done():
					case <-time.After(time.Second):
					}
				default:
					f.ServeHTTP(w, r)
				}
			}))
			defer s.Close()
			client := s.Client()
			client.Timeout = 30 * time.Millisecond
			_, err := (Planner{BaseURL: s.URL, API: api, Client: client}).CompileWithOptions(ctx, "Task", CompileOptions{ValidationRepairRounds: 3})
			mu.Lock()
			n := calls
			mu.Unlock()
			if err == nil || n != 1 {
				t.Fatalf("retried %s: calls=%d err=%v", mode, n, err)
			}
			if mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatalf("lost cancellation: %v", err)
			}
		})
	}
}

// schemaDiagnostic is the error a served reply produces at the schema check.
func schemaDiagnostic(t *testing.T, patch bool, reply string) string {
	t.Helper()
	c, err := compileContract(patch, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.decode(clean(reply))
	if err == nil {
		t.Fatalf("fixture passed the schema: %s", reply)
	}
	return err.Error()
}
