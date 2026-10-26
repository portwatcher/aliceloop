package jsonschema

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
)

// Contract binds a Go output type to its strict schema. Swapping the output
// type of a model request means building a new Contract; nothing else in
// this package knows the type.
type Contract struct {
	Type        reflect.Type
	Annotations Annotations
	Schema      Schema
}

// New generates the contract of t, a struct or pointer to struct.
func New(t reflect.Type, annotations Annotations) (*Contract, error) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	s, err := Generate(t, annotations)
	if err != nil {
		return nil, err
	}
	return &Contract{Type: t, Annotations: annotations, Schema: s}, nil
}

// Decode validates a strict wire reply and returns the canonical JSON the Go
// type decodes: nulls become absent fields and map entries become objects.
// Schema violations are reported before any domain validation runs.
func (c *Contract) Decode(data []byte) ([]byte, error) {
	if err := Validate(c.Schema, data); err != nil {
		return nil, err
	}
	value, err := decode(data)
	if err != nil {
		return nil, err
	}
	canonical, err := c.canonical(value, c.Type, Field{}, "$")
	if err != nil {
		return nil, err
	}
	return json.Marshal(canonical)
}

func (c *Contract) canonical(value any, t reflect.Type, a Field, path string) (any, error) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if value == nil {
		return nil, nil
	}
	switch t.Kind() {
	case reflect.Struct:
		object, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s: expected an object", path)
		}
		list, err := fields(t)
		if err != nil {
			return nil, err
		}
		out := make(map[string]any, len(object))
		for _, f := range list {
			v, present := object[f.name]
			if !present || v == nil {
				continue
			}
			if out[f.name], err = c.canonical(v, f.reflected.Type, c.Annotations[typeName(t)+"."+f.name], path+"."+f.name); err != nil {
				return nil, err
			}
		}
		return out, nil
	case reflect.Map:
		entries, ok := value.([]any)
		if !ok {
			return nil, fmt.Errorf("%s: expected an array of entries", path)
		}
		items, key := itemsOf(a), entryKey(a)
		out := make(map[string]any, len(entries))
		for i, raw := range entries {
			entry, _ := raw.(map[string]any)
			name, ok := entry[key].(string)
			if !ok {
				return nil, fmt.Errorf("%s[%d]: entry needs a string %s", path, i, key)
			}
			if _, duplicate := out[name]; duplicate {
				return nil, fmt.Errorf("%s: duplicate %s %q", path, key, name)
			}
			v, err := c.canonical(entry["value"], t.Elem(), items, fmt.Sprintf("%s[%q]", path, name))
			if err != nil {
				return nil, err
			}
			out[name] = v
		}
		return out, nil
	case reflect.Slice, reflect.Array:
		list, ok := value.([]any)
		if !ok {
			return nil, fmt.Errorf("%s: expected an array", path)
		}
		out := make([]any, len(list))
		for i, item := range list {
			v, err := c.canonical(item, t.Elem(), itemsOf(a), fmt.Sprintf("%s[%d]", path, i))
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	}
	return value, nil
}

// Wire renders a Go value in the strict wire form: every field present,
// zero optional fields as null and maps as sorted entries. It is the inverse
// of Decode and serves fixtures and examples shown to a model.
func (c *Contract) Wire(v any) ([]byte, error) {
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}
	if rv.Type() != c.Type {
		return nil, fmt.Errorf("jsonschema: contract is for %s, not %s", c.Type, rv.Type())
	}
	out, err := c.wire(rv, Field{}, false)
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

func (c *Contract) wire(rv reflect.Value, a Field, nullable bool) (any, error) {
	// A set pointer is a present value even when it points to zero, such as
	// a condition's min: 0; only omitempty zero values mean absence.
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, nil
		}
		rv, nullable = rv.Elem(), false
	}
	if nullable && rv.IsZero() {
		return nil, nil
	}
	switch rv.Kind() {
	case reflect.Struct:
		list, err := fields(rv.Type())
		if err != nil {
			return nil, err
		}
		out := make(map[string]any, len(list))
		for _, f := range list {
			fa := c.Annotations[typeName(rv.Type())+"."+f.name]
			if out[f.name], err = c.wire(rv.Field(f.index), fa, f.effectiveNullable(fa)); err != nil {
				return nil, err
			}
		}
		return out, nil
	case reflect.Map:
		keys := make([]string, 0, rv.Len())
		for _, key := range rv.MapKeys() {
			keys = append(keys, key.String())
		}
		sort.Strings(keys)
		out := make([]any, 0, len(keys))
		for _, key := range keys {
			v, err := c.wire(rv.MapIndex(reflect.ValueOf(key).Convert(rv.Type().Key())), itemsOf(a), false)
			if err != nil {
				return nil, err
			}
			out = append(out, map[string]any{entryKey(a): key, "value": v})
		}
		return out, nil
	case reflect.Slice, reflect.Array:
		out := make([]any, rv.Len())
		for i := range out {
			v, err := c.wire(rv.Index(i), itemsOf(a), false)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	}
	return rv.Interface(), nil
}

func itemsOf(a Field) Field {
	if a.Items != nil {
		return *a.Items
	}
	return Field{}
}
