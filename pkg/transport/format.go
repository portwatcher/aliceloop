package transport

import (
	"encoding/json"
	"fmt"
	"regexp"
)

// Format requests a strict structured reply. Schema is pre-rendered JSON so
// its property order, which models follow when they write, survives encoding.
type Format struct {
	Name   string
	Schema json.RawMessage
}

func (f *Format) jsonSchema() map[string]any {
	return map[string]any{"type": "json_schema", "name": f.Name, "schema": f.Schema, "strict": true}
}

// responses is the Responses API text.format field.
func (f *Format) responses() map[string]any {
	return map[string]any{"format": f.jsonSchema()}
}

// Chat returns the Chat Completions response_format field.
func (f *Format) Chat() map[string]any {
	return map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": f.Name, "schema": f.Schema, "strict": true}}
}

var formatName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// boundFormat admits only the structured output shapes the adapters send:
// Responses text.format and Chat Completions response_format, each either
// plain text or a strict json_schema. The schema is part of the request body,
// so the byte bound on input tokens already prices it; any other key, such as
// an output verbosity control, is refused because nothing here bounds it.
func boundFormat(api string, data map[string]any) (bool, error) {
	text, hasText := data["text"]
	responseFormat, hasResponseFormat := data["response_format"]
	switch {
	case hasText && api != "responses":
		return false, fmt.Errorf("spend guard allows text.format only on Responses")
	case hasResponseFormat && api != "chat/completions":
		return false, fmt.Errorf("spend guard allows response_format only on Chat Completions")
	case hasText:
		object, ok := text.(map[string]any)
		if !ok || len(object) != 1 || object["format"] == nil {
			return false, fmt.Errorf("spend guard cannot bound text fields other than format")
		}
		format, ok := object["format"].(map[string]any)
		if !ok {
			return false, fmt.Errorf("spend guard: invalid text.format")
		}
		return boundSchemaFormat(format, format)
	case hasResponseFormat:
		format, ok := responseFormat.(map[string]any)
		if !ok {
			return false, fmt.Errorf("spend guard: invalid response_format")
		}
		if format["type"] == "json_schema" {
			if len(format) != 2 {
				return false, fmt.Errorf("spend guard cannot bound response_format fields beyond json_schema")
			}
			inner, ok := format["json_schema"].(map[string]any)
			if !ok {
				return false, fmt.Errorf("spend guard: invalid response_format.json_schema")
			}
			return boundSchemaFormat(format, inner)
		}
		return boundSchemaFormat(format, nil)
	}
	return false, nil
}

// boundSchemaFormat checks one format object; schema holds the name, schema
// and strict fields, which Responses inlines and Chat Completions nests.
func boundSchemaFormat(format, schema map[string]any) (bool, error) {
	switch format["type"] {
	case "text":
		if len(format) != 1 {
			return false, fmt.Errorf("spend guard: text format takes no options")
		}
		return false, nil
	case "json_schema":
	default:
		return false, fmt.Errorf("spend guard supports only text or strict json_schema output formats")
	}
	for key := range schema {
		switch key {
		case "type", "name", "schema", "strict", "description":
		default:
			return false, fmt.Errorf("spend guard cannot bound output format field %s", key)
		}
	}
	name, _ := schema["name"].(string)
	if !formatName.MatchString(name) {
		return false, fmt.Errorf("spend guard: output schema needs a name of 1-64 letters, digits, _ or -")
	}
	if _, ok := schema["schema"].(map[string]any); !ok || schema["strict"] != true {
		return false, fmt.Errorf("spend guard requires a strict output schema object")
	}
	return true, nil
}
