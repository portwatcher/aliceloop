package planner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/jsonschema"
	"gopkg.in/yaml.v3"
)

// testTask is the compile target of these tests: a named list of input
// steps, small enough to read in a fixture and validated like a real target.
type testTask struct {
	Version string     `json:"version" yaml:"version"`
	Name    string     `json:"name" yaml:"name"`
	Steps   []testStep `json:"steps" yaml:"steps"`
}

type testStep struct {
	Action     string `json:"action" yaml:"action"`
	Key        string `json:"key,omitempty" yaml:"key,omitempty"`
	DurationMS int    `json:"duration_ms,omitempty" yaml:"duration_ms,omitempty"`
	Template   string `json:"template,omitempty" yaml:"template,omitempty"`
}

var testTarget = Target[testTask]{
	Name:         "aliceloop_test_task",
	Instructions: "You compile task descriptions to AliceLoop test tasks.",
	Annotations: jsonschema.Annotations{
		"testTask.version": {Enum: []any{"1.0"}},
		"testStep.action":  {Enum: []any{"tap", "wait", "key_tap", "key_hold"}},
	},
	Validate: func(t *testTask) error {
		if t.Name == "" || len(t.Steps) == 0 {
			return fmt.Errorf("a task needs a name and at least one step")
		}
		for i, s := range t.Steps {
			if s.Action == "key_tap" && s.Key == "" {
				return fmt.Errorf("steps[%d]: key_tap needs a key", i)
			}
		}
		return nil
	},
}

// compileTask compiles to the test target and returns the result alone.
func compileTask(ctx context.Context, p Planner, prompt string, options CompileOptions) (*testTask, error) {
	c, err := Compile(ctx, p, testTarget, prompt, options)
	if err != nil {
		return nil, err
	}
	return c.Result, nil
}

// validTask is a task the test target accepts.
const validTask = `version: "1.0"
name: repair_fixture
steps:
  - {action: wait, duration_ms: 1}
`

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
// schema asks for: task YAML becomes the result, a YAML {assumptions,
// result} envelope a result with assumptions, and an {"ask_user": ...}
// object a question round. Fixtures that do not decode stay verbatim, so
// malformed output still reaches the schema check, and so does a question
// the schema does not offer.
func strictReply(t *testing.T, body []byte, reply string) string {
	t.Helper()
	name, schema := requestFormat(body)
	if name != testTarget.Name {
		return reply
	}
	asking := strings.Contains(schema, `"ask_user"`)
	c, err := compileContract(testTarget, asking)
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
		return wire(t, c, askingReply[testTask]{AskUser: ask.AskUser})
	}
	if envelope, ok := envelopeFixture(trimmed); ok {
		if asking {
			return wire(t, c, askingReply[testTask]{Assumptions: envelope.Assumptions, Result: &envelope.Result})
		}
		return wire(t, c, envelope)
	}
	d := yaml.NewDecoder(bytes.NewReader([]byte(trimmed)))
	d.KnownFields(true)
	var result testTask
	if d.Decode(&result) != nil {
		return reply
	}
	if asking {
		return wire(t, c, askingReply[testTask]{Result: &result})
	}
	return wire(t, c, finalReply[testTask]{Result: result})
}

// envelopeFixture reads a YAML fixture written as {assumptions, result}.
func envelopeFixture(text string) (finalReply[testTask], bool) {
	var envelope struct {
		Assumptions []Assumption `yaml:"assumptions"`
		Result      testTask     `yaml:"result"`
	}
	d := yaml.NewDecoder(bytes.NewReader([]byte(text)))
	d.KnownFields(true)
	if d.Decode(&envelope) != nil || envelope.Result.Version == "" {
		return finalReply[testTask]{}, false
	}
	return finalReply[testTask]{Assumptions: envelope.Assumptions, Result: envelope.Result}, true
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
