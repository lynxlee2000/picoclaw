package plugins

import (
	"encoding/json"
	"strings"
	"testing"
)

func manifestJSONWithSchema(schema string, extra map[string]any) []byte {
	obj := map[string]any{"$schema": schema, "name": "demo.plugin"}
	for k, v := range extra {
		obj[k] = v
	}
	data, _ := json.Marshal(obj)
	return data
}

func manifestJSON(extra map[string]any) []byte {
	return manifestJSONWithSchema(ManifestSchema, extra)
}

func TestManifestValidation110(t *testing.T) {
	for _, test := range []struct {
		name     string
		fields   map[string]any
		invalid  bool
		warnings int
	}{
		{"minimal", nil, false, 0},
		{
			"full 1.1.0 metadata",
			map[string]any{
				"displayName":       "Demo Plugin",
				"version":           "rolling",
				"homepage":          "not a URL",
				"license":           "custom",
				"privacyPolicyUrl":  "not-a-url-still-valid-string",
				"termsOfServiceUrl": "https://example.org/terms",
			},
			false,
			0,
		},
		{"unknown top level", map[string]any{"tools": true}, false, 1},
		{"foreign namespace object", map[string]any{"extensions": map[string]any{"org.other": map[string]any{"k": 7}}}, false, 0},
		{"extensions scalar fatal in 1.1.0", map[string]any{"extensions": 7}, true, 0},
		{"extensions null fatal in 1.1.0", map[string]any{"extensions": nil}, true, 0},
		{"extensions non-object namespace fatal in 1.1.0", map[string]any{"extensions": map[string]any{"org.other": 7}}, true, 0},
		{"extensions null namespace fatal in 1.1.0", map[string]any{"extensions": map[string]any{"org.other": nil}}, true, 0},
		{"displayName wrong type", map[string]any{"displayName": 123}, true, 0},
		{"privacyPolicyUrl null", map[string]any{"privacyPolicyUrl": nil}, true, 0},
		{"termsOfServiceUrl wrong type", map[string]any{"termsOfServiceUrl": []string{"a"}}, true, 0},
		{"schema null", map[string]any{"$schema": nil}, true, 0},
		{"unsupported schema", map[string]any{"$schema": "https://example.org/plugin.json"}, true, 0},
		{"uppercase", map[string]any{"name": "Demo"}, true, 0},
		{"double dot", map[string]any{"name": "a..b"}, true, 0},
		{"double hyphen", map[string]any{"name": "a--b"}, true, 0},
		{"long name", map[string]any{"name": strings.Repeat("a", 65)}, true, 0},
		{"wrong metadata type", map[string]any{"version": 1}, true, 0},
		{"null metadata", map[string]any{"description": nil}, true, 0},
		{"author extra", map[string]any{"author": map[string]any{"other": "x"}}, true, 0},
		{"author null value", map[string]any{"author": map[string]any{"name": nil}}, true, 0},
		{"keywords null element", map[string]any{"keywords": []any{nil}}, true, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			m, diagnostics, err := ParseManifest(manifestJSONWithSchema(ManifestSchema110, test.fields))
			if (err != nil) != test.invalid {
				t.Fatalf("err=%v", err)
			}
			if !test.invalid {
				if len(diagnostics) != test.warnings {
					t.Fatalf("diagnostics=%v", diagnostics)
				}
				if m.SpecVersion() != SpecVersion110 {
					t.Fatalf("SpecVersion=%q", m.SpecVersion())
				}
			}
		})
	}
	for _, data := range []string{"null", "[]", "{}", "{", string(manifestJSON(nil)) + "{}"} {
		if _, _, err := ParseManifest([]byte(data)); err == nil {
			t.Fatalf("accepted %s", data)
		}
	}
}

func TestManifestValidation100Compat(t *testing.T) {
	for _, test := range []struct {
		name     string
		fields   map[string]any
		invalid  bool
		warnings int
	}{
		{"minimal 1.0.0", nil, false, 0},
		{"extensions scalar non-fatal in 1.0.0", map[string]any{"extensions": 7}, false, 1},
		{"extensions null non-fatal in 1.0.0", map[string]any{"extensions": nil}, false, 1},
		{"foreign namespace scalar allowed in 1.0.0", map[string]any{"extensions": map[string]any{"org.other": 7}}, false, 0},
		{
			"1.1.0 fields treated as unknown warnings on 1.0.0",
			map[string]any{"displayName": "Demo", "privacyPolicyUrl": "https://example.org/p", "termsOfServiceUrl": "https://example.org/t"},
			false,
			3,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			m, diagnostics, err := ParseManifest(manifestJSONWithSchema(ManifestSchema100, test.fields))
			if (err != nil) != test.invalid {
				t.Fatalf("err=%v", err)
			}
			if !test.invalid {
				if len(diagnostics) != test.warnings {
					t.Fatalf("diagnostics=%v", diagnostics)
				}
				if m.SpecVersion() != SpecVersion100 {
					t.Fatalf("SpecVersion=%q", m.SpecVersion())
				}
			}
		})
	}
}

func TestEffectiveDisplayName(t *testing.T) {
	if got := (PluginManifest{Name: "my-plugin", DisplayName: "My Plugin"}).EffectiveDisplayName(); got != "My Plugin" {
		t.Fatalf("got %q", got)
	}
	if got := (PluginManifest{Name: "my-plugin", DisplayName: "   "}).EffectiveDisplayName(); got != "my-plugin" {
		t.Fatalf("whitespace displayName fallback got %q", got)
	}
	if got := (PluginManifest{Name: "my-plugin"}).EffectiveDisplayName(); got != "my-plugin" {
		t.Fatalf("empty displayName fallback got %q", got)
	}
}
