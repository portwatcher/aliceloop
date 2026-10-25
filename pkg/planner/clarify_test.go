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

	"github.com/portwatcher/aliceloop/pkg/clarify"
)

const askRound = `{"ask_user":{"reason":"The sprint binding is missing.","questions":[{"id":"sprint","header":"Sprint","question":"Which key sprints?","options":[{"label":"Shift"},{"label":"RMB","description":"right mouse button"}]},{"id":"team","question":"Who is in the team?","multi_select":true}]}}`

// fakeChat replies in order and records the messages of every request.
type fakeChat struct {
	t        *testing.T
	replies  []string
	requests [][]map[string]any
}

func (f *fakeChat) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Messages []map[string]any `json:"messages"`
	}
	if e := json.NewDecoder(r.Body).Decode(&body); e != nil {
		f.t.Error(e)
	}
	f.requests = append(f.requests, body.Messages)
	reply := f.replies[0]
	if len(f.replies) > 1 {
		f.replies = f.replies[1:]
	}
	json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": reply}}}})
}

func TestCompileAsksThenContinuesWithAnswers(t *testing.T) {
	example, e := os.ReadFile("../../examples/gacha_daily.alice.yaml")
	if e != nil {
		t.Fatal(e)
	}
	fake := &fakeChat{t: t, replies: []string{askRound, string(example)}}
	s := httptest.NewServer(fake)
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "local"}
	clarifier := clarify.Scripted{Answers: map[string]clarify.Answer{"sprint": {Selected: []string{"RMB"}}}}
	r, e := p.CompileWithOptions(context.Background(), "Daily task", CompileOptions{Clarifier: clarifier})
	if e != nil || r.Name != "gacha_daily" {
		t.Fatalf("compile=%v %v", r, e)
	}
	if len(fake.requests) != 2 {
		t.Fatalf("requests=%d", len(fake.requests))
	}
	system := fake.requests[0][0]["content"].(string)
	if !strings.Contains(system, "ask_user") {
		t.Fatal("clarification guide missing when a clarifier is available")
	}
	second := fake.requests[1]
	if len(second) != 4 || second[2]["role"] != "assistant" || second[2]["content"] != askRound {
		t.Fatalf("conversation did not retain the question: %+v", second)
	}
	answers := second[3]["content"].(string)
	if !strings.Contains(answers, `"selected":["RMB"]`) || !strings.Contains(answers, `"id":"team","skipped":true`) || !strings.Contains(answers, "Rounds remaining: 2.") {
		t.Fatalf("answers message: %s", answers)
	}
	if !strings.Contains(system, "up to 3 question rounds") || !strings.Contains(system, "one fact per question") {
		t.Fatal("guide does not state the round budget and one-fact rule")
	}
}

func TestCompileWithoutClarifierReportsQuestions(t *testing.T) {
	fake := &fakeChat{t: t, replies: []string{askRound}}
	s := httptest.NewServer(fake)
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "local"}
	_, e := p.Compile(context.Background(), "Daily task")
	var needs *CompilationNeedsInputError
	if !errors.As(e, &needs) || len(needs.Questions) != 2 || needs.Questions[0].ID != "sprint" || !strings.Contains(e.Error(), "sprint: Which key sprints?") {
		t.Fatalf("error=%v", e)
	}
	if strings.Contains(fake.requests[0][0]["content"].(string), "ask_user") {
		t.Fatal("clarification guide sent without a clarifier")
	}
	fake.replies = []string{askRound, askRound, askRound}
	_, e = p.CompileWithOptions(context.Background(), "Daily task", CompileOptions{Clarifier: clarify.Scripted{}, MaxRounds: 1})
	if !errors.As(e, &needs) || len(fake.requests) != 3 {
		t.Fatalf("round cap: error=%v requests=%d", e, len(fake.requests))
	}
	if last, _ := fake.requests[2][3]["content"].(string); !strings.Contains(last, "No rounds remain") {
		t.Fatalf("final round was not announced: %s", last)
	}
	fake.replies = []string{`{"ask_user":{"reason":"empty","questions":[]}}`}
	if _, e = p.CompileWithOptions(context.Background(), "Daily task", CompileOptions{Clarifier: clarify.Scripted{}}); e == nil || errors.As(e, &needs) {
		t.Fatalf("invalid clarification request accepted: %v", e)
	}
	fake.replies = []string{askRound}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = p.CompileWithOptions(context.Background(), "Daily task", CompileOptions{Clarifier: cancelledAsk{ctx}}); e == nil || !strings.Contains(e.Error(), "clarification") {
		t.Fatalf("clarifier failure not reported: %v", e)
	}
}

type cancelledAsk struct{ ctx context.Context }

func (c cancelledAsk) Ask(context.Context, clarify.Request) ([]clarify.Answer, error) {
	return nil, c.ctx.Err()
}
