package decider

import (
	"context"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

// turnerFunc is a Turner for tests.
type turnerFunc func(context.Context, transport.TurnRequest) (transport.TurnReply, error)

func (f turnerFunc) Turn(ctx context.Context, req transport.TurnRequest) (transport.TurnReply, error) {
	return f(ctx, req)
}

// With a Turner (a coding agent), the LLM decider needs no endpoint: the
// same request, with the frame and the strict choose tool, goes to it.
func TestLLMDeciderAnswersThroughATurner(t *testing.T) {
	var got transport.TurnRequest
	turner := turnerFunc(func(_ context.Context, req transport.TurnRequest) (transport.TurnReply, error) {
		got = req
		return transport.TurnReply{Calls: []transport.ToolCall{{ID: "c1", Name: "choose", Arguments: `{"choice":"b","reason":"it matches"}`}}, Usage: transport.Usage{InputTokens: 3}}, nil
	})
	d, err := Build(ProviderLLM, Options{Turner: turner})
	if err != nil {
		t.Fatal(err)
	}
	scores, err := d.(LLMDecider).RankVisualChoices(context.Background(), `{"node":"x"}`, "rules", []nav.Choice{{ID: "a", Description: "A"}, {ID: "b", Description: "B"}}, []byte("png"))
	if err != nil || len(scores) != 2 || scores[0].ChoiceID != "b" || scores[0].Probability != 1 {
		t.Fatalf("%+v %v", scores, err)
	}
	if len(got.Tools) != 1 || got.Tools[0].Name != "choose" || len(got.Messages) != 1 || len(got.Messages[0].Images) != 1 || got.System != llmSystem {
		t.Fatalf("request %+v", got)
	}
	if _, err := Build(ProviderLLM, Options{}); err == nil {
		t.Fatal("an LLM without an endpoint or a turner was built")
	}
}
