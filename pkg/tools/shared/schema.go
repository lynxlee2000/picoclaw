package toolshared

import (
	"encoding/json"
	"sort"
	"strings"
)

// EmptyObjectSchema returns the minimal JSON object schema accepted by model
// providers when a tool exposes no input schema.
func EmptyObjectSchema() map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{},
		"required":   []string{},
	}
}

// SchemaMap decodes an MCP tool input schema into a JSON Schema object. It
// accepts an already decoded map directly and falls back to unmarshalling
// json.RawMessage, []byte or any other JSON-marshalable value. A nil or
// undecodable schema yields an empty map.
func SchemaMap(schema any) map[string]any {
	if schema == nil {
		return map[string]any{}
	}
	if schemaMap, ok := schema.(map[string]any); ok {
		return schemaMap
	}

	var jsonData []byte
	switch raw := schema.(type) {
	case json.RawMessage:
		jsonData = raw
	case []byte:
		jsonData = raw
	default:
		var err error
		jsonData, err = json.Marshal(schema)
		if err != nil {
			return map[string]any{}
		}
	}

	var result map[string]any
	if err := json.Unmarshal(jsonData, &result); err != nil {
		return map[string]any{}
	}
	return result
}

// SchemaProperty describes one property of an object schema.
type SchemaProperty struct {
	Name        string
	Type        string
	Description string
	Required    bool
}

// SchemaProperties extracts the sorted properties of an object schema. It
// returns nil when the schema has no object properties.
func SchemaProperties(schema any) []SchemaProperty {
	schemaMap := SchemaMap(schema)
	properties, ok := schemaMap["properties"].(map[string]any)
	if !ok || len(properties) == 0 {
		return nil
	}

	required := make(map[string]struct{})
	switch raw := schemaMap["required"].(type) {
	case []string:
		for _, name := range raw {
			required[name] = struct{}{}
		}
	case []any:
		for _, value := range raw {
			if name, ok := value.(string); ok {
				required[name] = struct{}{}
			}
		}
	}

	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	sort.Strings(names)

	params := make([]SchemaProperty, 0, len(names))
	for _, name := range names {
		param := SchemaProperty{Name: name}
		if propMap, ok := properties[name].(map[string]any); ok {
			if typeName, ok := propMap["type"].(string); ok {
				param.Type = strings.TrimSpace(typeName)
			}
			if desc, ok := propMap["description"].(string); ok {
				param.Description = strings.TrimSpace(desc)
			}
		}
		_, param.Required = required[name]
		params = append(params, param)
	}
	return params
}

// ParameterSummary is the wire-neutral summary of a tool input parameter
// shared by MCP dashboards and tool catalog responses.
type ParameterSummary struct {
	Name        string `json:"name"`
	Type        string `json:"type,omitempty"`
	Required    bool   `json:"required"`
	Description string `json:"description,omitempty"`
}

// SummarizeParameters converts a JSON Schema object into sorted parameter
// summaries, preserving rich type descriptors (array<T>, union, enum) and
// optionally transforming every string through transform (for example a redactor).
func SummarizeParameters(schema any, transform func(string) string) []ParameterSummary {
	schemaMap := SchemaMap(schema)
	properties, ok := schemaMap["properties"].(map[string]any)
	if !ok || len(properties) == 0 {
		return []ParameterSummary{}
	}
	required := make(map[string]struct{})
	switch values := schemaMap["required"].(type) {
	case []string:
		for _, name := range values {
			required[name] = struct{}{}
		}
	case []any:
		for _, value := range values {
			if name, ok := value.(string); ok {
				required[name] = struct{}{}
			}
		}
	}
	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	sort.Strings(names)
	apply := func(s string) string {
		if transform != nil {
			return transform(s)
		}
		return s
	}
	result := make([]ParameterSummary, 0, len(names))
	for _, name := range names {
		param := ParameterSummary{Name: apply(name)}
		_, param.Required = required[name]
		if property, ok := properties[name].(map[string]any); ok {
			param.Type = apply(summarizeSchemaType(property))
			if description, ok := property["description"].(string); ok {
				param.Description = apply(strings.TrimSpace(description))
			}
		}
		result = append(result, param)
	}
	return result
}

func summarizeSchemaType(property map[string]any) string {
	switch value := property["type"].(type) {
	case string:
		if value == "array" {
			if items, ok := property["items"].(map[string]any); ok {
				if itemType, ok := items["type"].(string); ok && itemType != "" {
					return "array<" + itemType + ">"
				}
			}
		}
		return value
	case []any:
		parts := make([]string, 0, len(value))
		for _, entry := range value {
			if text, ok := entry.(string); ok {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, " | ")
	}
	if _, ok := property["enum"]; ok {
		return "enum"
	}
	if _, ok := property["oneOf"]; ok {
		return "union"
	}
	if _, ok := property["anyOf"]; ok {
		return "union"
	}
	return ""
}
