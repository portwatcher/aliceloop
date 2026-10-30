package operator

import (
	"context"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/transport"
)

type turnerFunc func(context.Context, transport.TurnRequest) (transport.TurnReply, error)

func (f turnerFunc) Turn(ctx context.Context, req transport.TurnRequest) (transport.TurnReply, error) {
	return f(ctx, req)
}

// With a Turner (a coding agent), the operator needs no endpoint: the
// step request, frame included, goes to it and its act call is validated.
func TestLLMOperatorStepsThroughATurner(t *testing.T) {
	var got transport.TurnRequest
	op := LLM{Turner: turnerFunc(func(_ context.Context, req transport.TurnRequest) (transport.TurnReply, error) {
		got = req
		return transport.TurnReply{Calls: []transport.ToolCall{{ID: "c1", Name: "act", Arguments: `{"action":"key","x":0,"y":0,"key":"ESC","text":"","notches":0,"reason":"close it"}`}}}, nil
	})}
	a, err := op.Step(context.Background(), turn())
	if err != nil || a.Kind != Key || a.Key != "ESC" {
		t.Fatalf("action %+v err %v", a, err)
	}
	if len(got.Tools) != 1 || got.Tools[0].Name != "act" || len(got.Messages[0].Images) != 1 {
		t.Fatalf("request %+v", got)
	}
	if _, err := (LLM{}).Step(context.Background(), turn()); err == nil {
		t.Fatal("an operator without an endpoint or a turner stepped")
	}
}
