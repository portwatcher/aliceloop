package planner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/clarify"
)

// The local fixture exercises the normal clarification/compile validator;
// neither a paid model nor a real controller is involved.
func TestCompileNumericComparisonAfterClarification(t *testing.T) {
	const ask = `{"ask_user":{"reason":"The interaction binding is missing.","questions":[{"id":"interact","question":"Which key interacts?"}]}}`
	const body = `version: "1.0"
name: observed_quantities
target: {driver: sim}
perception:
  rois:
    available: {type: ocr_number, rect: [0, 0, 0.5, 1]}
    required: {type: ocr_number, rect: [0.5, 0, 0.5, 1]}
goal: {compare: {left_roi: available, right_roi: required, op: lt}}
choices:
  - id: interact
    description: Interact when the current quantity is sufficient
    when: {all: [{compare: {left_roi: available, right_roi: required, op: gte}}]}
    steps: [{action: key_tap, key: F}]
`
	fake := &fakeChat{t: t, replies: []string{ask, body}}
	s := httptest.NewServer(fake)
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "local"}
	r, err := p.CompileWithOptions(context.Background(), "Use the supplied calibrated quantity ROIs; ask only about the missing interaction key.", CompileOptions{
		Clarifier: clarify.Scripted{Answers: map[string]clarify.Answer{"interact": {Text: "F"}}},
	})
	if err != nil || r == nil || r.Goal == nil || r.Goal.Compare == nil || r.Goal.Compare.Op != "lt" {
		t.Fatalf("comparison did not compile: recipe=%+v err=%v", r, err)
	}
	if len(fake.requests) != 2 {
		t.Fatalf("unexpected clarification rounds: %d", len(fake.requests))
	}
	for _, req := range fake.requests {
		guide := req[0]["content"].(string)
		for _, rule := range []string{"left_roi: available, right_roi: required, op: gte", "including ne", "Do not ask for transient inventory amounts"} {
			if !strings.Contains(guide, rule) {
				t.Fatalf("comparison/clarifier contract missing: %q", rule)
			}
		}
	}
	when := r.Choices[0].When
	if !when.Match(map[string]string{"available": "5", "required": "5"}, "") || when.Match(map[string]string{"available": "5/10", "required": "5"}, "") {
		t.Fatal("compiled comparison lost strict runtime semantics")
	}
}
