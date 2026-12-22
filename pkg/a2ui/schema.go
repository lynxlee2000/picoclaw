package a2ui

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"

	js "github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed schema/*.json
var files embed.FS

const spec = "https://a2ui.org/specification/v1_0/"

var catalogs = map[string]string{BasicCatalog: "basic", CustomCatalog: "custom", LegacyCustomCatalog: "custom_v1", MCPCatalog: "mcp"}

func CatalogSchema(id string) json.RawMessage {
	b, _ := files.ReadFile("schema/" + catalogs[id] + ".json")
	return b
}

type validators struct {
	wire, client, renderer *js.Schema
	components, functions  map[string]*js.Schema
	customFields           map[string]map[string]*js.Schema
}

var schemas = sync.OnceValues(compile)

func compile() (*validators, error) {
	c := js.NewCompiler()
	c.AssertFormat()
	c.UseRegexpEngine(func(p string) (js.Regexp, error) {
		// Go's RE2 has no XID property names. Use the identifier classes below
		// only for the upstream Unicode identifier constraint.
		if p == `^[\p{XID_Start}_][\p{XID_Continue}]*$` {
			return identifier{}, nil
		}
		return regexp.Compile(p)
	})
	docs := map[string]map[string]any{}
	for _, name := range []string{"common_types", "agent_to_renderer", "renderer_to_agent", "renderer_capabilities", "catalog_definition", "basic", "custom", "custom_v1", "mcp"} {
		b, e := files.ReadFile("schema/" + name + ".json")
		if e != nil {
			return nil, e
		}
		var doc map[string]any
		// Catalog packages distribute common_types.json next to the catalog.
		if e = json.Unmarshal([]byte(strings.ReplaceAll(string(b), `"common_types.json#`, `"`+spec+"common_types.json#")), &doc); e != nil {
			return nil, e
		}
		id := doc["$id"].(string)
		docs[id] = doc
		if e = c.AddResource(id, doc); e != nil {
			return nil, e
		}
	}
	v := &validators{customFields: map[string]map[string]*js.Schema{}, components: map[string]*js.Schema{}, functions: map[string]*js.Schema{}}
	var e error
	if v.wire, e = c.Compile(spec + "agent_to_renderer.json"); e != nil {
		return nil, e
	}
	if v.client, e = c.Compile(spec + "renderer_to_agent.json"); e != nil {
		return nil, e
	}
	if v.renderer, e = c.Compile(spec + "renderer_capabilities.json"); e != nil {
		return nil, e
	}
	catalog, e := c.Compile(spec + "catalog_definition.json")
	if e != nil {
		return nil, e
	}
	for id := range catalogs {
		if e = catalog.Validate(docs[id]); e != nil {
			return nil, fmt.Errorf("%s: %w", id, e)
		}
		for section, dest := range map[string]map[string]*js.Schema{"components": v.components, "functions": v.functions} {
			for name := range obj(docs[id][section]) {
				ref := id + "#/" + section + "/" + name
				if section == "components" {
					if id == CustomCatalog {
						component, err := c.Compile(ref)
						if err != nil {
							return nil, err
						}
						v.customFields[name] = component.Properties
					}
					// Combine the component envelope with the selected catalog before
					// rejecting unknown fields (e.g. properties from an unrelated catalog).
					path := id + "/validate/" + name
					schema := map[string]any{"allOf": []any{map[string]any{"$ref": spec + "common_types.json#/$defs/ComponentCommon"}, map[string]any{"$ref": ref}}, "unevaluatedProperties": false}
					if e = c.AddResource(path, schema); e != nil {
						return nil, e
					}
					ref = path
				}
				dest[id+"#"+name], e = c.Compile(ref)
				if e != nil {
					return nil, e
				}
			}
		}
	}
	return v, nil
}
func obj(value any) map[string]any { v, _ := value.(map[string]any); return v }
func str(value any) string         { v, _ := value.(string); return v }
func checkDepth(v any, depth int) error {
	if depth > 48 {
		return errors.New("A2UI nesting exceeds limit")
	}
	switch x := v.(type) {
	case []any:
		for _, val := range x {
			if e := checkDepth(val, depth+1); e != nil {
				return e
			}
		}
	case Component:
		for k, val := range x {
			if unsafeKey(k) {
				return ErrPath
			}
			if e := checkDepth(val, depth+1); e != nil {
				return e
			}
		}
	}
	return nil
}
func Validate(messages []Message) error {
	_, e := decode(messages)
	return e
}

type operation struct {
	kind string
	body Component
}

func decode(messages []Message) ([]operation, error) {
	if len(messages) == 0 || len(messages) > 128 {
		return nil, errors.New("invalid message count")
	}
	v, e := schemas()
	if e != nil {
		return nil, e
	}
	var ops []operation
	total := 0
	for _, b := range messages {
		total += len(b)
		if total > MaxMessageBytes {
			return nil, errors.New("oversized A2UI payload")
		}
		var m Component
		if e = json.Unmarshal(b, &m); e != nil {
			return nil, e
		}
		if e = checkDepth(m, 0); e != nil {
			return nil, e
		}
		if e = v.wire.Validate(m); e != nil {
			return nil, e
		}
		for k, val := range m {
			if k == "version" {
				continue
			}
			body := obj(val)
			switch k {
			case "createSurface", "updateComponents", "updateDataModel", "deleteSurface":
			default:
				return nil, fmt.Errorf("unsupported agent message %q", k)
			}
			if id := str(body["surfaceId"]); len(id) == 0 || len(id) > 128 || strings.ContainsAny(id, "\x00\r\n") {
				return nil, errors.New("invalid surfaceId")
			}
			if id := str(body["catalogId"]); id != "" && catalogs[id] == "" {
				return nil, errors.New("unknown catalog")
			}
			if list, _ := body["components"].([]any); len(list) > MaxComponents {
				return nil, errors.New("component count exceeds limit")
			}
			ops = append(ops, operation{k, body})
		}
	}
	return ops, nil
}
func ValidateAction(raw Message) (Component, error) {
	var m Component
	if len(raw) > 65536 || json.Unmarshal(raw, &m) != nil || checkDepth(m, 0) != nil || m["action"] == nil {
		return nil, errors.New("invalid action")
	}
	v, e := schemas()
	if e != nil {
		return nil, e
	}
	if e = v.client.Validate(m); e != nil {
		return nil, e
	}
	return obj(m["action"]), nil
}

// ValidateRenderer checks the published renderer capabilities object. The
// Gateway accepts registered catalog IDs only, never inline implementations.
func ValidateRenderer(raw json.RawMessage) error {
	var value Component
	if len(raw) > 16384 || json.Unmarshal(raw, &value) != nil || obj(value["1.0"])["inlineCatalogs"] != nil {
		return errors.New("invalid renderer capabilities")
	}
	v, e := schemas()
	if e != nil {
		return e
	}
	return v.renderer.Validate(value)
}
