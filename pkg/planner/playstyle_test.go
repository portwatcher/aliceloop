package planner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
	"gopkg.in/yaml.v3"
)

func TestCompilePlaystyleTransmitsBaseAndPreservesExecutableRules(t *testing.T) {
	base, err := recipe.Load("../../examples/zzz_daily.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := os.ReadFile("testdata/playstyle.txt")
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := recipe.Load("testdata/playstyle.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for i := range fixture.Choices {
		fixture.Choices[i].Stage = "battery"
	}
	response, err := yaml.Marshal(map[string]any{"choices": fixture.Choices, "rois": fixture.Perception.ROIs, "remove_choices": []string{"defensive_assist_parry", "evasive_dodge_counter"}})
	if err != nil {
		t.Fatal(err)
	}
	// This is a transport/schema contract, not a live model-quality test.
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
			MaxTokens int `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if len(body.Messages) != 3 || body.MaxTokens < 8192 {
			t.Error("base/instructions/output capacity lost")
		}
		var reference string
		if err := json.Unmarshal(body.Messages[1].Content, &reference); err != nil {
			t.Error(err)
		}
		if !strings.Contains(reference, "claim_daily_activity") || !strings.Contains(reference, "activity_400_claimed") {
			t.Error("calibrated daily behavior absent from reference")
		}
		if !strings.Contains(string(body.Messages[2].Content), "data:image/png;base64,") || !strings.Contains(string(body.Messages[2].Content), "1200") {
			t.Error("playstyle or image was lost")
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(response)}}}})
	}))
	defer s.Close()
	strategy := "保留已有目标和日常，只修改玩法。\n" + strings.SplitN(string(prompt), "\n", 2)[1]
	r, err := (Planner{BaseURL: s.URL, Model: "test"}).CompileWithOptions(context.Background(), strategy, CompileOptions{BaseRecipe: base, Image: []byte("png")})
	if err != nil {
		t.Fatal(err)
	}
	if r.Target != base.Target || len(r.Stages) != len(base.Stages) || len(r.Choices) <= len(base.Choices) {
		t.Fatal("adapting combat discarded calibrated daily workflow")
	}
	charge := r.Choices[3]
	if charge.Steps[0].Action != "mouse_hold" || charge.Steps[0].DurationMS != 1200 || charge.Steps[1].Key != "E" || charge.Steps[1].Timing != "exact" {
		t.Fatal("hold semantics lost")
	}
	if r.Choices[0].Steps[1].Action != "wait_until" || r.Choices[1].Steps[0].Key != "RMB" || r.Choices[2].Steps[0].Key != "SPACE" {
		t.Fatal("conditional counter or character policy lost")
	}
}

func TestCompileReportsMissingPlaystyleEvidenceAndTruncation(t *testing.T) {
	finish := "stop"
	response := `{"needs_user":true,"reason":"Cannot observe active character or counter readiness","missing":["active character cue","counter cue"]}`
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": finish, "message": map[string]string{"content": response}}}})
	}))
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "test"}
	r, err := p.Compile(context.Background(), "Use actor-specific dodge counters")
	var missing *CompilationNeedsInputError
	if r != nil || !errors.As(err, &missing) || len(missing.Missing) != 2 {
		t.Fatalf("missing observations not reported: recipe=%v err=%v", r, err)
	}
	finish = "length"
	if _, err = p.Compile(context.Background(), "task"); err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("truncation ignored: %v", err)
	}
}
