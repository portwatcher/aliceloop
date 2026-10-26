package planner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/clarify"
)

const askRound = `{"ask_user":{"reason":"The sprint binding is missing.","questions":[{"id":"sprint","header":"Sprint","question":"Which key sprints?","options":[{"label":"Shift"},{"label":"RMB","description":"right mouse button"}]},{"id":"team","question":"Who is in the team?","multi_select":true}]}}`

// fakeChat replies in order and records the messages of every request. The
// recorded system message is followed by the response schema, since both
// instruct the model; fixtures are converted with strictReply.
type fakeChat struct {
	t        *testing.T
	replies  []string
	requests [][]map[string]any
}

func (f *fakeChat) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body struct {
		Messages []map[string]any `json:"messages"`
	}
	if e := json.Unmarshal(raw, &body); e != nil {
		f.t.Error(e)
	}
	if len(body.Messages) > 0 {
		body.Messages[0]["content"] = instructions(f.t, raw)
	}
	f.requests = append(f.requests, body.Messages)
	reply := f.replies[0]
	if len(f.replies) > 1 {
		f.replies = f.replies[1:]
	}
	json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": strictReply(f.t, raw, reply)}}}})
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
	if len(second) != 4 || second[2]["role"] != "assistant" || !strings.Contains(second[2]["content"].(string), `"ask_user":{"questions":[{"header":"Sprint"`) {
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

// TestCompileWithoutClarifierCannotAsk keeps compilation autonomous: without
// a clarifier, and once the rounds are spent, the reply schema has no
// question branch, so a question is a schema violation, never a stop.
func TestCompileWithoutClarifierCannotAsk(t *testing.T) {
	example, e := os.ReadFile("../../examples/gacha_daily.alice.yaml")
	if e != nil {
		t.Fatal(e)
	}
	fake := &fakeChat{t: t, replies: []string{askRound}}
	s := httptest.NewServer(fake)
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "local"}
	_, e = p.Compile(context.Background(), "Daily task")
	var violation errSchema
	if !errors.As(e, &violation) || !strings.Contains(e.Error(), `unknown field "ask_user"`) {
		t.Fatalf("question accepted without a clarifier: %v", e)
	}
	if guide := fake.requests[0][0]["content"].(string); strings.Contains(guide, "ask_user") || !strings.Contains(guide, "never stops to wait for a person") {
		t.Fatal("question branch offered without a clarifier")
	}
	fake.requests, fake.replies = nil, []string{askRound, string(example)}
	r, e := p.CompileWithOptions(context.Background(), "Daily task", CompileOptions{Clarifier: clarify.Scripted{}, MaxRounds: 1})
	if e != nil || r.Name != "gacha_daily" || len(fake.requests) != 2 {
		t.Fatalf("round cap: recipe=%v error=%v requests=%d", r, e, len(fake.requests))
	}
	if !strings.Contains(fake.requests[0][0]["content"].(string), `"ask_user"`) || strings.Contains(fake.requests[1][0]["content"].(string), `"ask_user"`) {
		t.Fatal("the question branch did not close after the last round")
	}
	if last, _ := fake.requests[1][3]["content"].(string); !strings.Contains(last, "No rounds remain") {
		t.Fatalf("final round was not announced: %s", last)
	}
	fake.replies = []string{askRound, askRound}
	if _, e = p.CompileWithOptions(context.Background(), "Daily task", CompileOptions{Clarifier: clarify.Scripted{}, MaxRounds: 1}); !errors.As(e, &violation) {
		t.Fatalf("question after the last round accepted: %v", e)
	}
	fake.replies = []string{`{"ask_user":{"reason":"empty","questions":[]}}`}
	if _, e = p.CompileWithOptions(context.Background(), "Daily task", CompileOptions{Clarifier: clarify.Scripted{}}); !errors.As(e, &violation) {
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
