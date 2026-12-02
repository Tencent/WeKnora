package openaicompletions

import (
	"bytes"
	"encoding/json"
)

// nullableToolParameters adapts nullable JSON Schema types for an opted-in
// relay. Decode into a copy and preserve numbers and non-schema values.
func nullableToolParameters(raw json.RawMessage) any {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var schema map[string]any
	if !json.Valid(raw) || decoder.Decode(&schema) != nil {
		return raw
	}
	lowerNullableToolTypes(schema)
	return schema
}

func lowerNullableToolTypes(schema map[string]any) {
	if schema == nil {
		return
	}
	if types, ok := schema["type"].([]any); ok && len(types) == 2 {
		for i, typ := range types {
			if typ != "null" {
				continue
			}
			switch concrete, _ := types[1-i].(string); concrete {
			case "array", "boolean", "integer", "number", "object", "string":
				schema["type"] = concrete
				schema["nullable"] = true
			}
		}
	}

	// Recurse through schema-bearing keywords. Values in defaults, examples,
	// and enums are ordinary user data and may themselves have a "type" key.
	for _, key := range []string{"properties", "patternProperties", "definitions", "$defs", "dependentSchemas"} {
		children, _ := schema[key].(map[string]any)
		for _, value := range children {
			child, _ := value.(map[string]any)
			lowerNullableToolTypes(child)
		}
	}
	for _, key := range []string{
		"items", "additionalItems", "additionalProperties", "unevaluatedProperties",
		"unevaluatedItems", "contains", "propertyNames", "not", "if", "then", "else",
	} {
		child, _ := schema[key].(map[string]any)
		lowerNullableToolTypes(child)
	}
	for _, key := range []string{"allOf", "anyOf", "oneOf", "prefixItems", "items"} {
		children, _ := schema[key].([]any)
		for _, value := range children {
			child, _ := value.(map[string]any)
			lowerNullableToolTypes(child)
		}
	}
}
