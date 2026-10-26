// Package jsonschema derives strict JSON Schemas from Go types for model
// structured outputs, checks replies against them, and converts between the
// strict wire form and the JSON the Go type decodes.
//
// Strict structured outputs require every object to list all of its
// properties as required and to forbid additional properties. Optional Go
// fields therefore become nullable, and maps, which strict schemas cannot
// describe, travel as arrays of {key, value} entries. Wire and Canonical
// translate between the two shapes, so the Go type stays the single source.
package jsonschema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// Schema is a JSON Schema document as sent to an API.
type Schema = map[string]any

// Field adds what the Go type cannot say: a description and constraints the
// model must respect. Constraints apply to non-null values; a nullable
// field's null always remains valid.
type Field struct {
	Description string
	Enum        []any
	Minimum     *float64
	Maximum     *float64
	// ExclusiveMinimum and ExclusiveMaximum bound values strictly.
	ExclusiveMinimum *float64
	ExclusiveMaximum *float64
	MinItems         *int
	MaxItems         *int
	Pattern          string
	// Items constrains the elements of an array or the values of a map.
	Items *Field
	// Optional makes a field nullable although it lacks omitempty, for
	// fields whose zero value takes a default. Required makes an omitempty
	// field non-nullable.
	Optional, Required bool
	// Key names the key property of a map's entries (default "key").
	Key string
}

// Annotations are keyed by "Type.field" (Go type name, JSON field name) for
// fields and by "Type" for a type's own description.
type Annotations map[string]Field

// Float and Int return pointers for Field bounds.
func Float(v float64) *float64 { return &v }
func Int(v int) *int           { return &v }

// Generate returns the strict schema of t, which must be a struct. Named
// struct types other than the root are emitted once under $defs, which also
// allows recursive types such as nested conditions.
func Generate(t reflect.Type, annotations Annotations) (Schema, error) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("jsonschema: root type %s is not a struct", t)
	}
	g := generator{annotations: annotations, defs: Schema{}, names: map[reflect.Type]string{}}
	root, err := g.object(t)
	if err != nil {
		return nil, err
	}
	if len(g.defs) > 0 {
		root["$defs"] = g.defs
	}
	return root, nil
}

type generator struct {
	annotations Annotations
	defs        Schema
	names       map[reflect.Type]string
}

// field describes one exported, JSON-visible struct field.
type field struct {
	name      string
	index     int
	nullable  bool
	reflected reflect.StructField
}

// fields lists t's JSON fields in declaration order. Embedded structs and
// fields tagged "-" are not supported by the strict contract.
func fields(t reflect.Type) ([]field, error) {
	var out []field
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		if f.Anonymous {
			return nil, fmt.Errorf("jsonschema: embedded field %s.%s is not supported", t.Name(), f.Name)
		}
		name, options, _ := strings.Cut(tag, ",")
		if name == "" {
			name = f.Name
		}
		nullable := f.Type.Kind() == reflect.Pointer || strings.Contains(","+options+",", ",omitempty,")
		out = append(out, field{name: name, index: i, nullable: nullable, reflected: f})
	}
	return out, nil
}

func (g *generator) annotation(t reflect.Type, name string) Field {
	return g.annotations[typeName(t)+"."+name]
}

func (f field) effectiveNullable(a Field) bool {
	return (f.nullable || a.Optional) && !a.Required
}

func (g *generator) object(t reflect.Type) (Schema, error) {
	list, err := fields(t)
	if err != nil {
		return nil, err
	}
	properties := Schema{}
	required := make([]string, 0, len(list))
	for _, f := range list {
		a := g.annotation(t, f.name)
		s, err := g.value(f.reflected.Type, a, f.effectiveNullable(a))
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", typeName(t), f.name, err)
		}
		properties[f.name] = s
		required = append(required, f.name)
	}
	s := Schema{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
	if d := g.annotations[typeName(t)].Description; d != "" {
		s["description"] = d
	}
	return s, nil
}

// ref returns a reference to t's definition, generating it on first use.
func (g *generator) ref(t reflect.Type) (Schema, error) {
	name, ok := g.names[t]
	if !ok {
		name = typeName(t)
		for _, taken := range g.names {
			if taken == name {
				return nil, fmt.Errorf("jsonschema: two types are named %s", name)
			}
		}
		g.names[t] = name
		g.defs[name] = Schema{} // placeholder for recursion
		s, err := g.object(t)
		if err != nil {
			return nil, err
		}
		g.defs[name] = s
	}
	return Schema{"$ref": "#/$defs/" + name}, nil
}

func (g *generator) value(t reflect.Type, a Field, nullable bool) (Schema, error) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	var s Schema
	switch t.Kind() {
	case reflect.Struct:
		ref, err := g.ref(t)
		if err != nil {
			return nil, err
		}
		options := []any{ref}
		if nullable {
			options = append(options, Schema{"type": "null"})
		}
		if len(options) == 1 && a.Description == "" {
			return ref, nil
		}
		s = Schema{"anyOf": options}
		if a.Description != "" {
			s["description"] = a.Description
		}
		return s, nil
	case reflect.String:
		s = Schema{"type": "string"}
	case reflect.Bool:
		s = Schema{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		s = Schema{"type": "integer"}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		s = Schema{"type": "integer", "minimum": 0}
	case reflect.Float32, reflect.Float64:
		s = Schema{"type": "number"}
	case reflect.Slice, reflect.Array:
		items := Field{}
		if a.Items != nil {
			items = *a.Items
		}
		element, err := g.value(t.Elem(), items, false)
		if err != nil {
			return nil, err
		}
		s = Schema{"type": "array", "items": element}
		if t.Kind() == reflect.Array {
			s["minItems"], s["maxItems"] = t.Len(), t.Len()
		}
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return nil, fmt.Errorf("jsonschema: map keys must be strings")
		}
		items := Field{}
		if a.Items != nil {
			items = *a.Items
		}
		element, err := g.value(t.Elem(), items, false)
		if err != nil {
			return nil, err
		}
		key := entryKey(a)
		entry := Schema{"type": "object", "properties": Schema{key: Schema{"type": "string"}, "value": element}, "required": []string{key, "value"}, "additionalProperties": false}
		s = Schema{"type": "array", "items": entry}
	default:
		return nil, fmt.Errorf("jsonschema: unsupported kind %s", t.Kind())
	}
	constrain(s, a)
	if nullable {
		s["type"] = []any{s["type"], "null"}
		if enum, ok := s["enum"].([]any); ok {
			s["enum"] = append(enum, nil)
		}
	}
	return s, nil
}

func constrain(s Schema, a Field) {
	if a.Description != "" {
		s["description"] = a.Description
	}
	if len(a.Enum) > 0 {
		s["enum"] = append([]any(nil), a.Enum...)
	}
	for key, bound := range map[string]*float64{"minimum": a.Minimum, "maximum": a.Maximum, "exclusiveMinimum": a.ExclusiveMinimum, "exclusiveMaximum": a.ExclusiveMaximum} {
		if bound != nil {
			s[key] = *bound
		}
	}
	if a.MinItems != nil {
		s["minItems"] = *a.MinItems
	}
	if a.MaxItems != nil {
		s["maxItems"] = *a.MaxItems
	}
	if a.Pattern != "" {
		s["pattern"] = a.Pattern
	}
}

func entryKey(a Field) string {
	if a.Key != "" {
		return a.Key
	}
	return "key"
}

// typeName strips package paths and generic arguments, which $defs keys and
// annotation keys cannot carry.
func typeName(t reflect.Type) string {
	name, _, _ := strings.Cut(t.Name(), "[")
	return name
}

// Marshal renders a schema with sorted keys, except that properties follow
// the declaration order kept in required: models emit fields in schema order,
// so declarations such as ROIs precede the choices that use them.
func Marshal(s Schema) ([]byte, error) {
	var b bytes.Buffer
	if err := encode(&b, s, nil); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func encode(b *bytes.Buffer, v any, order []string) error {
	if list, ok := v.([]any); ok {
		b.WriteByte('[')
		for i, item := range list {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := encode(b, item, nil); err != nil {
				return err
			}
		}
		b.WriteByte(']')
		return nil
	}
	object, ok := v.(Schema)
	if !ok {
		data, err := json.Marshal(v)
		b.Write(data)
		return err
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if len(order) == len(keys) {
		keys = order
	}
	var required []string
	switch list := object["required"].(type) {
	case []string:
		required = list
	case []any:
		for _, item := range list {
			name, _ := item.(string)
			required = append(required, name)
		}
	}
	b.WriteByte('{')
	for i, key := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		name, _ := json.Marshal(key)
		b.Write(name)
		b.WriteByte(':')
		var inner []string
		if key == "properties" {
			inner = required
		}
		if err := encode(b, object[key], inner); err != nil {
			return err
		}
	}
	b.WriteByte('}')
	return nil
}
