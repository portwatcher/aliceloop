package planner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/jsonschema"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// strictSchema asserts what strict structured outputs require of every
// object: all properties required and no additional properties.
func strictSchema(t *testing.T, v any, path string) {
	t.Helper()
	switch s := v.(type) {
	case jsonschema.Schema:
		if s["type"] == "object" {
			properties, _ := s["properties"].(jsonschema.Schema)
			required, _ := s["required"].([]string)
			if s["additionalProperties"] != false || len(required) != len(properties) {
				t.Errorf("%s is not strict", path)
			}
		}
		for key, child := range s {
			strictSchema(t, child, path+"/"+key)
		}
	case []any:
		for _, child := range s {
			strictSchema(t, child, path+"[]")
		}
	}
}

func TestCompileContractsAreStrict(t *testing.T) {
	for _, variant := range [][2]bool{{false, false}, {false, true}, {true, false}, {true, true}} {
		c, err := compileContract(variant[0], variant[1])
		if err != nil {
			t.Fatal(err)
		}
		strictSchema(t, c.contract.Schema, c.format.Name)
		_, asks := c.contract.Schema["properties"].(jsonschema.Schema)["ask_user"]
		if asks != variant[1] {
			t.Errorf("variant %v offers ask_user=%v", variant, asks)
		}
	}
	r, err := recoveryContract()
	if err != nil {
		t.Fatal(err)
	}
	strictSchema(t, r.contract.Schema, "recovery")
}

// TestRecipeSchemaRoundTripsEveryExample proves the schema admits every
// recipe the validator accepts: each example and fixture goes to the strict
// wire form, through the schema check, and back to an identical recipe.
func TestRecipeSchemaRoundTripsEveryExample(t *testing.T) {
	c, err := compileContract(false, false)
	if err != nil {
		t.Fatal(err)
	}
	paths, _ := filepath.Glob("../../examples/*.alice.yaml")
	paths = append(paths, "testdata/playstyle.alice.yaml")
	if len(paths) < 6 {
		t.Fatalf("examples not found: %v", paths)
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			want, err := recipe.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			data, err := c.contract.Wire(finalReply[recipe.Recipe]{Result: *want})
			if err != nil {
				t.Fatal(err)
			}
			out, err := c.decode(string(data))
			if err != nil {
				t.Fatalf("schema rejects a valid recipe: %v", err)
			}
			got, err := recipe.Parse(out.Result)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("round trip changed the recipe:\n%+v\n%+v", got, want)
			}
		})
	}
}

// structuredServer serves one fixed reply and records request bodies.
func structuredServer(t *testing.T, api, status string, reply func(body []byte) string) (*[][]byte, *httptest.Server) {
	t.Helper()
	var bodies [][]byte
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, body)
		text := reply(body)
		if api == "responses" {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "output": []any{map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": text}}}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": status, "message": map[string]string{"content": text}}}})
	}))
	t.Cleanup(s.Close)
	return &bodies, s
}

func TestCompileRequestCarriesStrictSchema(t *testing.T) {
	for api, path := range map[string]string{"responses": "text.format", "chat/completions": "response_format.json_schema"} {
		t.Run(api, func(t *testing.T) {
			status := "stop"
			if api == "responses" {
				status = "completed"
			}
			bodies, s := structuredServer(t, api, status, func(body []byte) string { return strictReply(t, body, repairValidRecipe) })
			if _, err := (Planner{BaseURL: s.URL, API: api, Model: "offline"}).Compile(context.Background(), "Task"); err != nil {
				t.Fatal(err)
			}
			var request map[string]any
			if err := json.Unmarshal((*bodies)[0], &request); err != nil {
				t.Fatal(err)
			}
			format := request
			for _, key := range strings.Split(path, ".") {
				format = format[key].(map[string]any)
			}
			schema, _ := format["schema"].(map[string]any)
			if format["strict"] != true || format["name"] != "aliceloop_recipe" || schema["additionalProperties"] != false || schema["$defs"] == nil {
				t.Fatalf("request lacks the strict schema: %v", format)
			}
			// The schema keeps declaration order: perception precedes choices.
			text := string((*bodies)[0])
			if strings.Index(text, `"perception":`) > strings.Index(text, `"choices":`) {
				t.Fatal("schema properties lost declaration order")
			}
		})
	}
}

func TestSchemaViolationIsRejectedBeforeValidation(t *testing.T) {
	_, s := structuredServer(t, "chat/completions", "stop", func(body []byte) string {
		return strictReply(t, body, strings.Replace(repairValidRecipe, `version: "1.0"`, `version: "2.0"`, 1))
	})
	_, err := (Planner{BaseURL: s.URL, Model: "offline"}).Compile(context.Background(), "Task")
	var violation errSchema
	if !errors.As(err, &violation) || !strings.Contains(err.Error(), `$.result.version: "2.0" is not one of ["1.0"]`) || strings.Contains(err.Error(), "unsupported recipe version") {
		t.Fatalf("schema violation reached recipe validation: %v", err)
	}
}

func TestTruncatedRepliesAreRejected(t *testing.T) {
	full := func(body []byte) string { return strictReply(t, body, repairValidRecipe) }
	half := func(body []byte) string { s := full(body); return s[:len(s)/2] }
	for name, c := range map[string]struct {
		api, status string
		reply       func([]byte) string
		want        string
		calls       int
	}{
		"responses incomplete": {"responses", "incomplete", full, "did not complete", 1},
		"chat length":          {"chat/completions", "length", full, "truncated", 1},
		// A reply cut short without a truncation signal fails the schema and
		// may be repaired like any other completed invalid reply.
		"cut JSON": {"chat/completions", "stop", half, "not valid JSON", 2},
	} {
		t.Run(name, func(t *testing.T) {
			bodies, s := structuredServer(t, c.api, c.status, c.reply)
			_, err := (Planner{BaseURL: s.URL, API: c.api, Model: "offline"}).CompileWithOptions(context.Background(), "Task", CompileOptions{ValidationRepairRounds: 1})
			if err == nil || !strings.Contains(err.Error(), c.want) || len(*bodies) != c.calls {
				t.Fatalf("calls=%d err=%v", len(*bodies), err)
			}
		})
	}
}

const assumedRecipe = `assumptions:
  - assumption: The interact key is F.
    basis: default
    reason: The request names no binding for interacting.
    verify: Press F beside an interactable object and confirm the prompt is consumed.
result:
  version: "1.0"
  name: assumed_binding
  target: {driver: sim}
  perception:
    rois:
      screen: {type: screen_text, rect: [0, 0, 1, 1]}
  knowledge: {game_rules: ""}
  choices:
    - id: done
      description: Interact once the prompt is visible.
      when: {roi: screen, contains: Ready}
      complete: true
      steps: [{action: key_tap, key: F}]
`

func TestCompileReturnsAssumptions(t *testing.T) {
	reply := assumedRecipe
	_, s := structuredServer(t, "chat/completions", "stop", func(body []byte) string { return strictReply(t, body, reply) })
	p := Planner{BaseURL: s.URL, Model: "offline"}
	c, err := p.CompileTask(context.Background(), "Interact when ready", CompileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	a := c.Assumptions
	if c.Recipe.Name != "assumed_binding" || len(a) != 1 || a[0].Basis != BasisDefault || !strings.Contains(a[0].Verify, "Press F") {
		t.Fatalf("assumptions lost: %+v", a)
	}
	for name, broken := range map[string]string{
		"web search without source": strings.Replace(assumedRecipe, "basis: default", "basis: web_search", 1),
		"empty verify":              strings.Replace(assumedRecipe, "verify: Press F beside an interactable object and confirm the prompt is consumed.", `verify: " "`, 1),
		"unknown basis":             strings.Replace(assumedRecipe, "basis: default", "basis: guess", 1),
	} {
		reply = broken
		var violation errSchema
		if _, err = p.CompileTask(context.Background(), "Interact when ready", CompileOptions{}); !errors.As(err, &violation) {
			t.Errorf("%s accepted: %v", name, err)
		}
	}
}

// TestSchemaViolationsAreRepairable: a reply in a retired or wrong format is
// a schema violation, which the opt-in repair rounds may correct.
func TestSchemaViolationsAreRepairable(t *testing.T) {
	replies := []string{`{"ask_user":{"reason":"Who?","questions":[{"id":"team","question":"Who is in the team?"}]}}`, repairValidRecipe}
	f, srv := completedRepairServer(t, "chat/completions", replies...)
	r, err := (Planner{BaseURL: srv.URL, Model: "offline"}).CompileWithOptions(context.Background(), "Task", CompileOptions{ValidationRepairRounds: 1})
	if err != nil || r == nil || len(f.snapshot()) != 2 {
		t.Fatalf("schema violation not repaired: requests=%d err=%v", len(f.snapshot()), err)
	}
	feedback := repairMessages(f.snapshot()[1], "chat/completions")
	if last := feedback[len(feedback)-1].(map[string]any)["content"].(string); !strings.Contains(last, `unknown field "ask_user"`) {
		t.Fatalf("repair feedback lacks the schema diagnostic: %s", last)
	}
}
