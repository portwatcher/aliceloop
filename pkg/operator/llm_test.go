package operator

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func turn() Turn {
	return Turn{Rules: "the rules", State: `{"kind":"unknown_screen"}`, Frame: []byte("\x89PNG\r\n\x1a\n"), Width: 1024, Height: 576,
		History: []Record{{Step: 1, Action: Action{Kind: Key, Key: "ESC", Reason: "close the popup"}, Result: "screen unchanged"}}}
}

func TestLLMOperatorAsksForOneStepWithTheFrame(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"act","arguments":"{\"action\":\"click\",\"x\":500,\"y\":300,\"key\":\"\",\"text\":\"\",\"notches\":0,\"reason\":\"the confirm button\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`))
	}))
	defer server.Close()
	op := LLM{BaseURL: server.URL, APIKey: "k", Model: "m", API: "chat_completions"}
	a, err := op.Step(context.Background(), turn())
	if err != nil || a.Kind != Click || a.X != 500 || a.Y != 300 || a.Reason != "the confirm button" {
		t.Fatalf("action %+v err %v", a, err)
	}
	body, _ := json.Marshal(got)
	for _, want := range []string{`"name":"act"`, "data:image/png;base64,", `"detail":"high"`, "1024x576", "the rules", "1. key ESC: close the popup → screen unchanged", `"enum":["click","double_click"`} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("request lacks %q: %s", want, body)
		}
	}
	if a.String() != "click (500,300): the confirm button" {
		t.Fatal(a.String())
	}
}

func TestLLMOperatorRejectsInvalidStepsAndMissingCalls(t *testing.T) {
	reply := `{"choices":[{"message":{"role":"assistant","content":"I would click"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(reply)) }))
	defer server.Close()
	op := LLM{BaseURL: server.URL, Model: "m", API: "chat_completions"}
	if _, err := op.Step(context.Background(), turn()); err == nil || !strings.Contains(err.Error(), "did not call act") {
		t.Fatalf("text reply: %v", err)
	}
	reply = `{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"act","arguments":"{\"action\":\"click\",\"x\":5000,\"y\":1,\"key\":\"\",\"text\":\"\",\"notches\":0,\"reason\":\"\"}"}}]},"finish_reason":"tool_calls"}],"usage":{}}`
	if _, err := op.Step(context.Background(), turn()); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("out of frame: %v", err)
	}
	if _, err := op.Step(context.Background(), Turn{}); err == nil {
		t.Fatal("a frame is required")
	}
}

func TestActionValidation(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		valid bool
	}{
		{`{"action":"drag","x":2,"y":3,"x2":99,"y2":99,"duration_ms":700}`, true},
		{`{"action":"drag","x":2,"y":3,"x2":100,"y2":99,"duration_ms":700}`, false},
		{`{"action":"drag","x":2,"y":3,"x2":99,"y2":99,"duration_ms":0}`, false},
		{`{"action":"drag","x":2,"y":3,"x2":99,"y2":99,"duration_ms":5001}`, false},
		{`{"action":"zoom","x":50,"y":40,"width":50,"height":60}`, true},
		{`{"action":"zoom","x":50,"y":40,"width":51,"height":60}`, false},
		{`{"action":"zoom","x":0,"y":0,"width":0,"height":60}`, false},
	} {
		var a Action
		if err := json.Unmarshal([]byte(tc.raw), &a); err != nil {
			t.Fatal(err)
		}
		if err := a.Validate(100, 100); (err == nil) != tc.valid {
			t.Fatalf("%s: %v", tc.raw, err)
		}
	}

	for _, a := range []Action{{Kind: Key, Key: "ESC"}, {Kind: Type, Text: "player one"}, {Kind: Scroll, X: 1, Y: 1, Notches: -3}, {Kind: Done}, {Kind: GiveUp}, {Kind: Wait}, {Kind: RightClick, X: 99, Y: 99}} {
		if err := a.Validate(100, 100); err != nil {
			t.Fatalf("%+v: %v", a, err)
		}
	}
	for _, a := range []Action{{Kind: Key, Key: "DELETE"}, {Kind: Type, Text: "a\nb"}, {Kind: Type, Text: strings.Repeat("x", MaxText+1)}, {Kind: Type},
		{Kind: Scroll, X: 1, Y: 1}, {Kind: Scroll, X: 1, Y: 1, Notches: 11}, {Kind: Click, X: 100, Y: 0}, {Kind: "fly"}} {
		if err := a.Validate(100, 100); err == nil {
			t.Fatalf("%+v must be refused", a)
		}
	}
}

type gate struct{ allowed int }

func (g *gate) Allow(context.Context) error {
	if g.allowed <= 0 {
		return errors.New("capped")
	}
	g.allowed--
	return nil
}
func (*gate) Guarded(ctx context.Context) context.Context { return ctx }

type fixedOp struct{ calls int }

func (*fixedOp) Name() string { return "fixed" }
func (f *fixedOp) Step(context.Context, Turn) (Action, error) {
	f.calls++
	return Action{Kind: Done}, nil
}

func TestCappedOperatorStopsAtTheCap(t *testing.T) {
	inner := &fixedOp{}
	c := Capped{Operator: inner, Cap: &gate{allowed: 1}}
	if _, err := c.Step(context.Background(), turn()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Step(context.Background(), turn()); err == nil || inner.calls != 1 || c.Name() != "fixed/capped" {
		t.Fatalf("cap: %v calls %d", err, inner.calls)
	}
}
