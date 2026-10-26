package jsonschema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"strings"
)

// Validate checks a JSON document against a schema made by Generate. It
// covers exactly the keywords Generate emits, so a reply that a provider did
// not constrain is rejected before any domain validation reads it.
func Validate(s Schema, data []byte) error {
	value, err := decode(data)
	if err != nil {
		return err
	}
	return check(s, s, value, "$")
}

// decode reads exactly one JSON value, keeping numbers exact.
func decode(data []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var value any
	if err := d.Decode(&value); err != nil {
		return nil, fmt.Errorf("reply is not valid JSON: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("reply contains data after the JSON value")
	}
	return value, nil
}

func check(root, s Schema, value any, path string) error {
	if ref, ok := s["$ref"].(string); ok {
		name := strings.TrimPrefix(ref, "#/$defs/")
		defs, _ := root["$defs"].(Schema)
		target, ok := defs[name].(Schema)
		if !ok {
			return fmt.Errorf("%s: schema reference %s is undefined", path, ref)
		}
		return check(root, target, value, path)
	}
	if options, ok := s["anyOf"].([]any); ok {
		// Report the first non-null branch's diagnostic: "expected null" says
		// nothing about why the actual value failed.
		var diagnostic error
		for _, option := range options {
			o, _ := option.(Schema)
			err := check(root, o, value, path)
			if err == nil {
				return nil
			}
			if diagnostic == nil && o["type"] != "null" {
				diagnostic = err
			}
		}
		if diagnostic == nil {
			diagnostic = fmt.Errorf("%s: matches no allowed form", path)
		}
		return diagnostic
	}
	if err := checkType(s["type"], value, path); err != nil {
		return err
	}
	if value == nil {
		return nil
	}
	if enum, ok := s["enum"].([]any); ok && !inEnum(enum, value) {
		return fmt.Errorf("%s: %s is not one of %s", path, show(value), show(enum))
	}
	switch v := value.(type) {
	case map[string]any:
		return checkObject(root, s, v, path)
	case []any:
		if n, ok := number(s["minItems"]); ok && float64(len(v)) < n {
			return fmt.Errorf("%s: needs at least %v items, has %d", path, n, len(v))
		}
		if n, ok := number(s["maxItems"]); ok && float64(len(v)) > n {
			return fmt.Errorf("%s: allows at most %v items, has %d", path, n, len(v))
		}
		items, _ := s["items"].(Schema)
		for i, item := range v {
			if items != nil {
				if err := check(root, items, item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
		}
	case json.Number:
		n, _ := v.Float64()
		if bound, ok := number(s["minimum"]); ok && n < bound {
			return fmt.Errorf("%s: %s is below the minimum %v", path, v, bound)
		}
		if bound, ok := number(s["maximum"]); ok && n > bound {
			return fmt.Errorf("%s: %s is above the maximum %v", path, v, bound)
		}
		if bound, ok := number(s["exclusiveMinimum"]); ok && n <= bound {
			return fmt.Errorf("%s: %s must be greater than %v", path, v, bound)
		}
		if bound, ok := number(s["exclusiveMaximum"]); ok && n >= bound {
			return fmt.Errorf("%s: %s must be less than %v", path, v, bound)
		}
	case string:
		if pattern, ok := s["pattern"].(string); ok {
			re, err := regexp.Compile(pattern)
			if err != nil {
				return fmt.Errorf("%s: schema pattern: %w", path, err)
			}
			if !re.MatchString(v) {
				return fmt.Errorf("%s: %s does not match %s", path, show(v), pattern)
			}
		}
	}
	return nil
}

func checkObject(root, s Schema, v map[string]any, path string) error {
	properties, _ := s["properties"].(Schema)
	for key := range v {
		if _, ok := properties[key]; !ok {
			return fmt.Errorf("%s: unknown field %q", path, key)
		}
	}
	for _, key := range requiredNames(s) {
		if _, ok := v[key]; !ok {
			return fmt.Errorf("%s: missing required field %q (use null when it does not apply)", path, key)
		}
	}
	for _, key := range requiredNames(s) {
		if err := check(root, properties[key].(Schema), v[key], path+"."+key); err != nil {
			return err
		}
	}
	return nil
}

func requiredNames(s Schema) []string {
	switch list := s["required"].(type) {
	case []string:
		return list
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			name, _ := item.(string)
			out = append(out, name)
		}
		return out
	}
	return nil
}

func checkType(spec, value any, path string) error {
	var names []string
	switch t := spec.(type) {
	case nil:
		return nil
	case string:
		names = []string{t}
	case []any:
		for _, item := range t {
			name, _ := item.(string)
			names = append(names, name)
		}
	}
	for _, name := range names {
		if hasType(name, value) {
			return nil
		}
	}
	return fmt.Errorf("%s: expected %s, got %s", path, strings.Join(names, " or "), kind(value))
}

func hasType(name string, value any) bool {
	switch name {
	case "null":
		return value == nil
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "number":
		_, ok := value.(json.Number)
		return ok
	case "integer":
		n, ok := value.(json.Number)
		if !ok {
			return false
		}
		f, err := n.Float64()
		return err == nil && f == math.Trunc(f) && !math.IsInf(f, 0)
	}
	return false
}

func kind(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case json.Number:
		return "number"
	}
	return fmt.Sprintf("%T", value)
}

func inEnum(enum []any, value any) bool {
	for _, option := range enum {
		if option == nil {
			continue
		}
		if n, ok := value.(json.Number); ok {
			f, _ := n.Float64()
			if bound, ok := number(option); ok && f == bound {
				return true
			}
			continue
		}
		if option == value {
			return true
		}
	}
	return false
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case float64:
		return n, true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func show(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	if len(data) > 120 {
		return string(data[:117]) + "..."
	}
	return string(data)
}
