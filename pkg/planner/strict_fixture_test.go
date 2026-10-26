package planner

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
	"gopkg.in/yaml.v3"
)

// requestFormat returns the structured output name and schema a request
// asked for, from Responses text.format or Chat Completions response_format.
func requestFormat(body []byte) (string, string) {
	var request struct {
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
	if json.Unmarshal(body, &request) != nil {
		return "", ""
	}
	if f := request.Text.Format; f.Name != "" {
		return f.Name, string(f.Schema)
	}
	f := request.ResponseFormat.JSONSchema
	return f.Name, string(f.Schema)
}

// strictReply turns a readable fixture into the strict reply the request's
// schema asks for: recipe or patch YAML becomes the result, an
// {"ask_user": ...} object a question round, and recovery JSON the recovery
// reply. Fixtures that do not decode stay verbatim, so malformed output still
// reaches the schema check, and so does a question the schema does not offer.
func strictReply(t *testing.T, body []byte, reply string) string {
	t.Helper()
	name, schema := requestFormat(body)
	if name == "aliceloop_recovery" {
		var r Recovery
		if json.Unmarshal([]byte(reply), &r) != nil {
			return reply
		}
		c, err := recoveryContract()
		if err != nil {
			t.Fatal(err)
		}
		return wire(t, c, r)
	}
	if name != "aliceloop_recipe" && name != "aliceloop_recipe_patch" {
		return reply
	}
	patch, asking := name == "aliceloop_recipe_patch", strings.Contains(schema, `"ask_user"`)
	c, err := compileContract(patch, asking)
	if err != nil {
		t.Fatal(err)
	}
	trimmed := clean(reply)
	if strings.HasPrefix(trimmed, "{") {
		var ask struct {
			AskUser *questionRound `json:"ask_user"`
		}
		if !asking || json.Unmarshal([]byte(trimmed), &ask) != nil || ask.AskUser == nil {
			return reply
		}
		if patch {
			return wire(t, c, askingReply[recipePatch]{AskUser: ask.AskUser})
		}
		return wire(t, c, askingReply[recipe.Recipe]{AskUser: ask.AskUser})
	}
	if envelope, ok := envelopeFixture(trimmed); ok && !patch {
		if asking {
			return wire(t, c, askingReply[recipe.Recipe]{Assumptions: envelope.Assumptions, Result: &envelope.Result})
		}
		return wire(t, c, envelope)
	}
	d := yaml.NewDecoder(bytes.NewReader([]byte(trimmed)))
	d.KnownFields(true)
	if patch {
		var result recipePatch
		if d.Decode(&result) != nil {
			return reply
		}
		if asking {
			return wire(t, c, askingReply[recipePatch]{Result: &result})
		}
		return wire(t, c, finalReply[recipePatch]{Result: result})
	}
	var result recipe.Recipe
	if d.Decode(&result) != nil {
		return reply
	}
	if asking {
		return wire(t, c, askingReply[recipe.Recipe]{Result: &result})
	}
	return wire(t, c, finalReply[recipe.Recipe]{Result: result})
}

// envelopeFixture reads a YAML fixture written as {assumptions, result}.
func envelopeFixture(text string) (finalReply[recipe.Recipe], bool) {
	var envelope struct {
		Assumptions []Assumption  `yaml:"assumptions"`
		Result      recipe.Recipe `yaml:"result"`
	}
	d := yaml.NewDecoder(bytes.NewReader([]byte(text)))
	d.KnownFields(true)
	if d.Decode(&envelope) != nil || envelope.Result.Version == "" {
		return finalReply[recipe.Recipe]{}, false
	}
	return finalReply[recipe.Recipe]{Assumptions: envelope.Assumptions, Result: envelope.Result}, true
}

func wire(t *testing.T, c *outputContract, v any) string {
	t.Helper()
	data, err := c.contract.Wire(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// instructions is what the model reads: the system prompt and the schema.
func instructions(t *testing.T, body []byte) string {
	t.Helper()
	var request struct {
		Messages []map[string]any `json:"messages"`
		Input    []map[string]any `json:"input"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		t.Fatal(err)
	}
	messages := append(request.Messages, request.Input...)
	system, _ := messages[0]["content"].(string)
	_, schema := requestFormat(body)
	return system + "\n" + schema
}
