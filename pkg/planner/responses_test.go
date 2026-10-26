package planner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestResponsesCompilationPatchAndRecoveryRemainValidated(t *testing.T) {
	reply := `choices:
  - id: charged_input
    description: Hold the attack
    steps:
      - action: mouse_hold
        key: LMB
        duration_ms: 1200
        timing: exact
      - action: key_hold
        key: E
        duration_ms: 900
        timing: exact
`
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses" {
			t.Error("planner did not use Responses")
		}
		body, _ := io.ReadAll(r.Body)
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": strictReply(t, body, reply)}}}}})
	}))
	defer s.Close()
	base, err := recipe.Load("../../examples/zzz_daily.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p := Planner{BaseURL: s.URL, Model: "gpt-6-astra", API: "responses", ReasoningEffort: "low"}
	r, err := p.CompileWithOptions(context.Background(), "Add charge inputs", CompileOptions{BaseRecipe: base})
	if err != nil {
		t.Fatal(err)
	}
	if r.Target != base.Target || len(r.Stages) != len(base.Stages) || r.Choices[0].Steps[0].DurationMS != 1200 {
		t.Fatal("lost calibrated workflow or hold semantics")
	}
	reply = `{"reason":"close popup","steps":[{"action":"key_tap","key":"ESC"}]}`
	if recovery, err := p.Recover(context.Background(), `{}`, []byte("png"), "popup"); err != nil || len(recovery.Steps) != 1 {
		t.Fatalf("recovery=%+v %v", recovery, err)
	}
	reply = `{"reason":"invalid","steps":[{"action":"shell"}]}`
	if _, err := p.Recover(context.Background(), `{}`, nil, "popup"); err == nil {
		t.Fatal("accepted invalid recovery steps")
	}
}
