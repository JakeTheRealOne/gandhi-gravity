package agentcmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"reflect"
	"strings"
	"unicode/utf8"
)

// validateSchemaDefinition checks --json-schema is a JSON Schema object.
// shortcut: supports the common subset (type, enum, const, required,
// properties, additionalProperties:false, items, minimum/maximum,
// minLength/maxLength); upgrade to a full JSON Schema library if advanced
// keywords (oneOf/anyOf/$ref/patternProperties) become required.
func validateSchemaDefinition(raw []byte) error {
	var schema any
	if err := json.Unmarshal(raw, &schema); err != nil {
		return fmt.Errorf("not valid JSON: %v", err)
	}
	obj, ok := schema.(map[string]any)
	if !ok {
		return fmt.Errorf("schema must be a JSON object")
	}
	if t, ok := obj["type"]; ok {
		if _, err := schemaTypes(t); err != nil {
			return err
		}
	}
	return nil
}

func compactJSON(raw []byte) []byte {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return raw
	}
	return buf.Bytes()
}

// validateInstance parses text as JSON and validates it against the schema.
func validateInstance(schemaRaw []byte, text string) error {
	var schema any
	if err := json.Unmarshal(schemaRaw, &schema); err != nil {
		return fmt.Errorf("schema: %v", err)
	}
	schemaObj, ok := schema.(map[string]any)
	if !ok {
		return fmt.Errorf("schema must be a JSON object")
	}
	var value any
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return fmt.Errorf("reply is not JSON: %v", err)
	}
	if dec.More() {
		return fmt.Errorf("reply has trailing JSON data")
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("reply has trailing JSON data")
	}
	return validateValue(schemaObj, value, "$")
}

func validateValue(schema map[string]any, v any, path string) error {
	if t, ok := schema["type"]; ok {
		types, err := schemaTypes(t)
		if err != nil {
			return err
		}
		if !matchesType(types, v) {
			return fmt.Errorf("%s: expected %s, got %s", path, strings.Join(types, "|"), jsonType(v))
		}
	}
	if enum, ok := schema["enum"].([]any); ok {
		matched := false
		for _, want := range enum {
			if jsonEqual(want, v) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("%s: value is not one of the enum values", path)
		}
	}
	if want, ok := schema["const"]; ok && !jsonEqual(want, v) {
		return fmt.Errorf("%s: value does not match const", path)
	}
	switch val := v.(type) {
	case map[string]any:
		if req, ok := schema["required"].([]any); ok {
			for _, r := range req {
				name, ok := r.(string)
				if !ok {
					continue
				}
				if _, present := val[name]; !present {
					return fmt.Errorf("%s: missing required property %q", path, name)
				}
			}
		}
		props, _ := schema["properties"].(map[string]any)
		for name, pv := range val {
			ps, ok := props[name].(map[string]any)
			if !ok {
				if ap, exists := schema["additionalProperties"]; exists {
					switch allow := ap.(type) {
					case bool:
						if !allow {
							return fmt.Errorf("%s: unexpected property %q", path, name)
						}
					case map[string]any:
						ps = allow
					}
				}
			}
			if ps != nil {
				if err := validateValue(ps, pv, path+"."+name); err != nil {
					return err
				}
			}
		}
	case []any:
		if items, ok := schema["items"].(map[string]any); ok {
			for i, item := range val {
				if err := validateValue(items, item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
		}
	case string:
		n := float64(utf8.RuneCountInString(val))
		if min, ok := schemaNumber(schema["minLength"]); ok && n < min {
			return fmt.Errorf("%s: string shorter than minLength", path)
		}
		if max, ok := schemaNumber(schema["maxLength"]); ok && n > max {
			return fmt.Errorf("%s: string longer than maxLength", path)
		}
	case json.Number:
		f, err := val.Float64()
		if err != nil {
			return fmt.Errorf("%s: invalid number", path)
		}
		if min, ok := schemaNumber(schema["minimum"]); ok && f < min {
			return fmt.Errorf("%s: number below minimum", path)
		}
		if max, ok := schemaNumber(schema["maximum"]); ok && f > max {
			return fmt.Errorf("%s: number above maximum", path)
		}
	}
	return nil
}

func schemaTypes(t any) ([]string, error) {
	switch tv := t.(type) {
	case string:
		return []string{tv}, nil
	case []any:
		out := make([]string, 0, len(tv))
		for _, item := range tv {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("schema type entries must be strings")
			}
			out = append(out, s)
		}
		return out, nil
	}
	return nil, fmt.Errorf("schema type must be a string or array of strings")
}

func matchesType(types []string, v any) bool {
	for _, t := range types {
		switch t {
		case "object":
			if _, ok := v.(map[string]any); ok {
				return true
			}
		case "array":
			if _, ok := v.([]any); ok {
				return true
			}
		case "string":
			if _, ok := v.(string); ok {
				return true
			}
		case "number":
			if _, ok := v.(json.Number); ok {
				return true
			}
		case "integer":
			if n, ok := v.(json.Number); ok {
				if _, err := n.Int64(); err == nil {
					return true
				}
				if f, err := n.Float64(); err == nil && math.Trunc(f) == f {
					return true
				}
			}
		case "boolean":
			if _, ok := v.(bool); ok {
				return true
			}
		case "null":
			if v == nil {
				return true
			}
		}
	}
	return false
}

func jsonType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case json.Number:
		return "number"
	case bool:
		return "boolean"
	}
	return "unknown"
}

func jsonEqual(a, b any) bool {
	var an, bn any
	if n, ok := a.(json.Number); ok {
		if f, err := n.Float64(); err == nil {
			an = f
		} else {
			an = a
		}
	} else {
		an = a
	}
	if n, ok := b.(json.Number); ok {
		if f, err := n.Float64(); err == nil {
			bn = f
		} else {
			bn = b
		}
	} else {
		bn = b
	}
	return reflect.DeepEqual(normalizeJSON(an), normalizeJSON(bn))
}

func normalizeJSON(v any) any {
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			out[k] = normalizeJSON(item)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = normalizeJSON(item)
		}
		return out
	}
	return v
}

func schemaNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}
