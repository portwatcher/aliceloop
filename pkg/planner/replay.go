package planner

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// requestVariant reads which reply schema a compile request asked for.
func requestVariant(request []byte) (patch, asking bool, err error) {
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
		return false, false, err
	}
	name, schema := body.Text.Format.Name, body.Text.Format.Schema
	if name == "" {
		name, schema = body.ResponseFormat.JSONSchema.Name, body.ResponseFormat.JSONSchema.Schema
	}
	if name != "aliceloop_recipe" {
		return false, false, fmt.Errorf("request does not ask for a compiled recipe (format %q)", name)
	}
	return false, strings.Contains(string(schema), `"ask_user"`), nil
}

// StrictReply renders a compilation as the strict reply a model returns to a
// full-recipe compile request, so offline fixtures and replay tools can
// stand in for the model.
func StrictReply(request []byte, c Compilation) ([]byte, error) {
	patch, asking, err := requestVariant(request)
	if err != nil {
		return nil, err
	}
	contract, err := compileContract(patch, asking)
	if err != nil || c.Recipe == nil {
		return nil, fmt.Errorf("strict reply needs a recipe: %v", err)
	}
	if asking {
		return contract.contract.Wire(askingReply[recipe.Recipe]{Assumptions: c.Assumptions, Result: c.Recipe})
	}
	return contract.contract.Wire(finalReply[recipe.Recipe]{Assumptions: c.Assumptions, Result: *c.Recipe})
}

// StrictQuestions renders a question round the same way; it fails when the
// request offers no question branch.
func StrictQuestions(request []byte, reason string, questions []clarify.Question) ([]byte, error) {
	patch, asking, err := requestVariant(request)
	if err != nil {
		return nil, err
	}
	if !asking {
		return nil, fmt.Errorf("the request offers no question branch")
	}
	contract, err := compileContract(patch, asking)
	if err != nil {
		return nil, err
	}
	return contract.contract.Wire(askingReply[recipe.Recipe]{AskUser: &questionRound{Reason: reason, Questions: questions}})
}
