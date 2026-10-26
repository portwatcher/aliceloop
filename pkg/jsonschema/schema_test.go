package jsonschema

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

type node struct {
	Kind     string          `json:"kind"`
	Weight   int             `json:"weight,omitempty"`
	Ratio    *float64        `json:"ratio,omitempty"`
	Children []node          `json:"children,omitempty"`
	Labels   map[string]leaf `json:"labels,omitempty"`
}

type leaf struct {
	Rect [2]float64 `json:"rect"`
	Note string     `json:"note,omitempty"`
}

type document struct {
	Version string `json:"version"`
	Root    node   `json:"root"`
	Extra   *leaf  `json:"extra,omitempty"`
	Count   uint   `json:"count"`
	Default int    `json:"default"`
}

var testAnnotations = Annotations{
	"document":         {Description: "test document"},
	"document.version": {Enum: []any{"1.0"}},
	"document.default": {Optional: true, Minimum: Float(1)},
	"node.kind":        {Enum: []any{"a", "b"}, Description: "node kind"},
	"node.weight":      {Minimum: Float(1), Maximum: Float(10)},
	"node.children":    {MaxItems: Int(3)},
	"node.labels":      {Key: "name", Description: "labels by name"},
	"leaf.rect":        {Items: &Field{Minimum: Float(0)}},
	"leaf.note":        {Pattern: "^[a-z]+$"},
}

func testContract(t *testing.T) *Contract {
	t.Helper()
	c, err := New(reflect.TypeOf(document{}), testAnnotations)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// strictObjects asserts the invariants strict structured outputs require of
// every object schema: all properties required, no additional properties.
func strictObjects(t *testing.T, v any, path string) {
	switch s := v.(type) {
	case Schema:
		if s["type"] == "object" {
			properties, _ := s["properties"].(Schema)
			required, _ := s["required"].([]string)
			if s["additionalProperties"] != false || len(required) != len(properties) {
				t.Errorf("%s: object is not strict: %v", path, s)
			}
			for _, name := range required {
				if _, ok := properties[name]; !ok {
					t.Errorf("%s: required %s is not a property", path, name)
				}
			}
		}
		for key, child := range s {
			strictObjects(t, child, path+"/"+key)
		}
	case []any:
		for _, child := range s {
			strictObjects(t, child, path+"[]")
		}
	}
}

func TestGenerateIsStrictAndOrdered(t *testing.T) {
	c := testContract(t)
	strictObjects(t, c.Schema, "#")
	data, err := Marshal(c.Schema)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{
		`"version":{"enum":["1.0"],"type":"string"}`,
		`"default":{"minimum":1,"type":["integer","null"]}`,
		`"count":{"minimum":0,"type":"integer"}`,
		`"$ref":"#/$defs/node"`,
		`"required":["name","value"]`,
		`"kind":{"description":"node kind","enum":["a","b"],"type":"string"}`,
		`"rect":{"items":{"minimum":0,"type":"number"},"maxItems":2,"minItems":2,"type":"array"}`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("schema lacks %s:\n%s", want, text)
		}
	}
	// Properties keep declaration order, so models write version before root.
	if strings.Index(text, `"version":`) > strings.Index(text, `"root":`) || strings.Index(text, `"root":`) > strings.Index(text, `"extra":`) {
		t.Errorf("properties lost declaration order: %s", text)
	}
	var round any
	if err = json.Unmarshal(data, &round); err != nil {
		t.Fatal(err)
	}
}

func TestRecursiveTypesUseDefinitions(t *testing.T) {
	c := testContract(t)
	defs := c.Schema["$defs"].(Schema)
	children := defs["node"].(Schema)["properties"].(Schema)["children"].(Schema)
	if children["items"].(Schema)["$ref"] != "#/$defs/node" {
		t.Fatalf("recursive children do not reference node: %v", children)
	}
}

func TestWireDecodeRoundTrip(t *testing.T) {
	c := testContract(t)
	ratio := 0.0 // a set pointer to zero stays a value, not null
	in := document{Version: "1.0", Count: 2, Root: node{Kind: "a", Weight: 3, Ratio: &ratio,
		Children: []node{{Kind: "b"}},
		Labels:   map[string]leaf{"z": {Rect: [2]float64{1, 2}}, "a": {Rect: [2]float64{0, 0}, Note: "ok"}}}}
	wire, err := c.Wire(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wire), `"ratio":0`) || !strings.Contains(string(wire), `"extra":null`) || !strings.Contains(string(wire), `"default":null`) || !strings.Contains(string(wire), `{"name":"a","value"`) {
		t.Fatalf("wire form is not strict: %s", wire)
	}
	canonical, err := c.Decode(wire)
	if err != nil {
		t.Fatalf("own wire form rejected: %v\n%s", err, wire)
	}
	var out document
	d := json.NewDecoder(strings.NewReader(string(canonical)))
	d.DisallowUnknownFields()
	if err = d.Decode(&out); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("round trip changed the value:\n%+v\n%+v", in, out)
	}
}

func TestValidateRejectsViolations(t *testing.T) {
	c := testContract(t)
	valid := map[string]any{"version": "1.0", "count": 0, "default": nil, "extra": nil,
		"root": map[string]any{"kind": "a", "weight": nil, "ratio": nil, "children": nil, "labels": nil}}
	cases := map[string]func(map[string]any){
		"unknown field":  func(m map[string]any) { m["surprise"] = 1 },
		"missing field":  func(m map[string]any) { delete(m, "extra") },
		"enum":           func(m map[string]any) { m["version"] = "2.0" },
		"null required":  func(m map[string]any) { m["version"] = nil },
		"integer":        func(m map[string]any) { m["count"] = 1.5 },
		"unsigned":       func(m map[string]any) { m["count"] = -1 },
		"nested enum":    func(m map[string]any) { m["root"].(map[string]any)["kind"] = "c" },
		"nested maximum": func(m map[string]any) { m["root"].(map[string]any)["weight"] = 11 },
		"max items":      func(m map[string]any) { m["root"].(map[string]any)["children"] = []any{nil, nil, nil, nil} },
		"fixed array":    func(m map[string]any) { m["extra"] = map[string]any{"rect": []any{1}, "note": nil} },
		"item minimum":   func(m map[string]any) { m["extra"] = map[string]any{"rect": []any{-1, 0}, "note": nil} },
		"pattern":        func(m map[string]any) { m["extra"] = map[string]any{"rect": []any{0, 0}, "note": "UP"} },
		"map entry fields": func(m map[string]any) {
			m["root"].(map[string]any)["labels"] = []any{map[string]any{"key": "a", "value": nil}}
		},
	}
	base, _ := json.Marshal(valid)
	if _, err := c.Decode(base); err != nil {
		t.Fatalf("valid document rejected: %v", err)
	}
	for name, mutate := range cases {
		var m map[string]any
		json.Unmarshal(base, &m)
		mutate(m)
		data, _ := json.Marshal(m)
		if _, err := c.Decode(data); err == nil {
			t.Errorf("%s: accepted %s", name, data)
		}
	}
	for name, data := range map[string]string{"truncated": string(base[:len(base)/2]), "trailing": string(base) + " {}", "yaml": "version: '1.0'"} {
		if _, err := c.Decode([]byte(data)); err == nil {
			t.Errorf("%s reply accepted", name)
		}
	}
}

func TestDecodeRejectsDuplicateMapKeys(t *testing.T) {
	c := testContract(t)
	entry := map[string]any{"name": "a", "value": map[string]any{"rect": []any{0, 0}, "note": nil}}
	doc := map[string]any{"version": "1.0", "count": 0, "default": nil, "extra": nil,
		"root": map[string]any{"kind": "a", "weight": nil, "ratio": nil, "children": nil, "labels": []any{entry, entry}}}
	data, _ := json.Marshal(doc)
	if _, err := c.Decode(data); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate key accepted: %v", err)
	}
}
