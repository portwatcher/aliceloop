package planner

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/clarify"
)

// requestVariant reads whether a compile request for the target offers a
// question branch.
func requestVariant(request []byte, name string) (asking bool, err error) {
	var body struct {
		Text struct {
			Format struct {
				Name   string          `json:"name"`
				Schema json.RawMessage `json:"schema"`
			} `json:"format"`
		} `json:"text"`
		ResponseFormat struct {
			JSONSchema struct {
				Name   string          `json:"name"`
				Schema json.RawMessage `json:"schema"`
			} `json:"json_schema"`
		} `json:"response_format"`
	}
	if err = json.Unmarshal(request, &body); err != nil {
		return false, err
	}
	got, schema := body.Text.Format.Name, body.Text.Format.Schema
	if got == "" {
		got, schema = body.ResponseFormat.JSONSchema.Name, body.ResponseFormat.JSONSchema.Schema
	}
	if got != name {
		return false, fmt.Errorf("request does not ask for %s (format %q)", name, got)
	}
	return strings.Contains(string(schema), `"ask_user"`), nil
}

// StrictReply renders a compilation as the strict reply a model returns to
// a compile request for the target, so offline fixtures and replay tools
// can stand in for the model.
func StrictReply[T any](request []byte, target Target[T], c Compilation[T]) ([]byte, error) {
	asking, err := requestVariant(request, target.Name)
	if err != nil {
		return nil, err
	}
	contract, err := compileContract(target, asking)
	if err != nil || c.Result == nil {
		return nil, fmt.Errorf("strict reply needs a result: %v", err)
	}
	if asking {
		return contract.contract.Wire(askingReply[T]{Assumptions: c.Assumptions, Result: c.Result})
	}
	return contract.contract.Wire(finalReply[T]{Assumptions: c.Assumptions, Result: *c.Result})
}

// StrictQuestions renders a question round the same way; it fails when the
// request offers no question branch.
func StrictQuestions[T any](request []byte, target Target[T], reason string, questions []clarify.Question) ([]byte, error) {
	asking, err := requestVariant(request, target.Name)
	if err != nil {
		return nil, err
	}
	if !asking {
		return nil, fmt.Errorf("the request offers no question branch")
	}
	contract, err := compileContract(target, asking)
	if err != nil {
		return nil, err
	}
	return contract.contract.Wire(askingReply[T]{AskUser: &questionRound{Reason: reason, Questions: questions}})
}
