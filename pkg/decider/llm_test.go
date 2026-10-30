package decider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

func TestLLMDeciderChoosesThroughOneStrictFunctionCall(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			t.Errorf("path %s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"choose","arguments":"{\"choice\":\"turn_right\",\"reason\":\"the door is on the right\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`))
	}))
	defer server.Close()
	var usage int
	ld := LLMDecider{BaseURL: server.URL, APIKey: "k", Model: "test-model", API: "chat_completions"}
	ld.OnUsage = func(transport.Usage) { usage++ }
	scores, err := ld.RankVisualChoices(context.Background(), `{"kind":"unknown_screen"}`, "rules here", candidates, []byte("\x89PNG\r\n\x1a\n"))
	if err != nil || scores[0].ChoiceID != "turn_right" || scores[0].Probability != 1 || scores[0].Reason != "the door is on the right" || usage != 1 {
		t.Fatalf("scores %v err %v usage %d", scores, err, usage)
	}
	tools, _ := got["tools"].([]any)
	if len(tools) != 1 || got["model"] != "test-model" {
		t.Fatalf("request %v", got)
	}
	tool := tools[0].(map[string]any)["function"].(map[string]any)
	params, _ := json.Marshal(tool["parameters"])
	if tool["name"] != "choose" || !strings.Contains(string(params), `"enum":["move_forward_probe","turn_right"]`) {
		t.Fatalf("tool %s", params)
	}
	body, _ := json.Marshal(got["messages"])
	if !strings.Contains(string(body), "rules here") || !strings.Contains(string(body), "data:image/png;base64,") || !strings.Contains(string(body), "turn_right: right") {
		t.Fatalf("messages %s", body)
	}
}

func TestLLMDeciderRejectsAnUnlistedOrMissingChoice(t *testing.T) {
	reply := `{"choices":[{"message":{"role":"assistant","content":"I would press escape"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(reply)) }))
	defer server.Close()
	d := LLMDecider{BaseURL: server.URL, Model: "m", API: "chat_completions"}
	if _, err := d.RankChoices(context.Background(), `{}`, "", candidates); err == nil || !strings.Contains(err.Error(), "did not call choose") {
		t.Fatalf("text reply: %v", err)
	}
	reply = `{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"choose","arguments":"{\"choice\":\"press_escape\",\"reason\":\"x\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	if _, err := d.RankChoices(context.Background(), `{}`, "", candidates); err == nil {
		t.Fatal("an unlisted id must be refused")
	}
	if _, err := d.RankChoices(context.Background(), `not json`, "", candidates); err == nil {
		t.Fatal("invalid state must be refused")
	}
	one, err := d.RankChoices(context.Background(), `{}`, "", candidates[:1])
	if err != nil || one[0].Probability != 1 {
		t.Fatalf("single choice: %v %v", one, err)
	}
}

func TestCappedBoundsCallsAndDollars(t *testing.T) {
	inner := &countingDecider{}
	spent := 0.0
	c := &Capped{Decider: inner, Cap: &Cap{MaxCalls: 2, MaxUSD: 0.5, Spent: func(context.Context) (float64, error) { return spent, nil }}}
	if _, err := c.RankChoices(context.Background(), `{}`, "", candidates); err != nil {
		t.Fatal(err)
	}
	spent = 0.6
	if _, err := c.RankChoices(context.Background(), `{}`, "", candidates); !errors.Is(err, ErrCapped) {
		t.Fatalf("dollar cap: %v", err)
	}
	spent = 0.1
	if _, err := c.RankVisualChoices(context.Background(), `{}`, "", candidates, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RankChoices(context.Background(), `{}`, "", candidates); !errors.Is(err, ErrCapped) {
		t.Fatalf("call cap: %v", err)
	}
	if calls, refused := c.Use(); calls != 2 || refused != 2 || inner.calls != 2 {
		t.Fatalf("use %d/%d inner %d", calls, refused, inner.calls)
	}
	if c.Name() != "counting/capped" {
		t.Fatal(c.Name())
	}
}

type countingDecider struct{ calls int }

func (*countingDecider) Name() string { return "counting" }
func (d *countingDecider) RankChoices(_ context.Context, _, _ string, choices []nav.Choice) ([]ScoredChoice, error) {
	d.calls++
	return []ScoredChoice{{ChoiceID: choices[0].ID, Probability: 1}}, nil
}
