package planner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResponsesCompilationRemainsValidated(t *testing.T) {
	reply := `version: "1.0"
name: charged_input
steps:
  - {action: key_hold, key: E, duration_ms: 1200}
`
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses" {
			t.Error("planner did not use Responses")
		}
		body, _ := io.ReadAll(r.Body)
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": strictReply(t, body, reply)}}}}})
	}))
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "gpt-6-astra", API: "responses", ReasoningEffort: "low"}
	r, err := compileTask(context.Background(), p, "Add charge inputs", CompileOptions{})
	if err != nil || r.Steps[0].DurationMS != 1200 {
		t.Fatalf("task=%+v err=%v", r, err)
	}
	reply = strings.Replace(reply, "{action: key_hold, key: E, duration_ms: 1200}", "{action: key_tap}", 1)
	if _, err := compileTask(context.Background(), p, "Add charge inputs", CompileOptions{}); err == nil || !strings.Contains(err.Error(), "key_tap needs a key") {
		t.Fatalf("the target's validation did not run: %v", err)
	}
}
