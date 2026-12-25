package plugins

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// object rejects JSON null as well as arrays/scalars. Go's ordinary Unmarshal
// accepts null for many fields, which is not sufficient for this specification.
func object(data []byte) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, fmt.Errorf("expected JSON object")
	}
	return fields, nil
}

func decodeField(data json.RawMessage, dest any) error {
	if string(data) == "null" {
		return fmt.Errorf("null is not allowed")
	}
	return json.Unmarshal(data, dest)
}

func ValidName(name string) bool {
	if len(name) < 1 || len(name) > 64 || strings.Contains(name, "--") || strings.Contains(name, "..") {
		return false
	}
	alnum := func(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }
	if !alnum(name[0]) || !alnum(name[len(name)-1]) {
		return false
	}
	for i := range name {
		if !alnum(name[i]) && name[i] != '-' && name[i] != '.' {
			return false
		}
	}
	return true
}

func sortedKeys[T any](m map[string]T) []string {
	return slices.Sorted(maps.Keys(m))
}

// ParseManifest implements the official Agent Plugins 1.0.0 and 1.1.0 schemas
// plus their normative non-fatal exceptions. It never fetches a schema over the
// network.
func ParseManifest(data []byte) (PluginManifest, []Diagnostic, error) {
	var manifest PluginManifest
	fields, err := object(data)
	if err != nil {
		return manifest, nil, err
	}
	rawSchema, hasSchema := fields["$schema"]
	if !hasSchema {
		return manifest, nil, fmt.Errorf("missing or unsupported $schema %q", "")
	}
	if err := decodeField(rawSchema, &manifest.Schema); err != nil {
		return manifest, nil, fmt.Errorf("$schema: %w", err)
	}
	specVersion := manifest.SpecVersion()
	if specVersion == "" {
		return manifest, nil, fmt.Errorf("missing or unsupported $schema %q", manifest.Schema)
	}

	var diagnostics []Diagnostic
	stringsByName := map[string]*string{
		"$schema": &manifest.Schema, "name": &manifest.Name, "version": &manifest.Version,
		"description": &manifest.Description, "homepage": &manifest.Homepage,
		"repository": &manifest.Repository, "license": &manifest.License,
	}
	if specVersion == SpecVersion110 {
		stringsByName["displayName"] = &manifest.DisplayName
		stringsByName["privacyPolicyUrl"] = &manifest.PrivacyPolicyURL
		stringsByName["termsOfServiceUrl"] = &manifest.TermsOfServiceURL
	}
	for _, key := range sortedKeys(fields) {
		if key == "$schema" {
			continue
		}
		raw := fields[key]
		if target, ok := stringsByName[key]; ok {
			if err := decodeField(raw, target); err != nil {
				return manifest, diagnostics, fmt.Errorf("%s: %w", key, err)
			}
			continue
		}
		switch key {
		case "author":
			author, err := object(raw)
			if err != nil {
				return manifest, diagnostics, fmt.Errorf("author: %w", err)
			}
			manifest.Author = &Author{}
			for name, value := range author {
				targets := map[string]*string{
					"name":  &manifest.Author.Name,
					"email": &manifest.Author.Email,
					"url":   &manifest.Author.URL,
				}
				target, ok := targets[name]
				if !ok {
					return manifest, diagnostics, fmt.Errorf("unknown author field %q", name)
				}
				if err := decodeField(value, target); err != nil {
					return manifest, diagnostics, fmt.Errorf("author.%s: %w", name, err)
				}
			}
		case "keywords":
			var values []json.RawMessage
			if err := decodeField(raw, &values); err != nil {
				return manifest, diagnostics, fmt.Errorf("keywords: %w", err)
			}
			for _, value := range values {
				var keyword string
				if err := decodeField(value, &keyword); err != nil {
					return manifest, diagnostics, fmt.Errorf("keyword: %w", err)
				}
				manifest.Keywords = append(manifest.Keywords, keyword)
			}
		case "extensions":
			extensions, err := parseExtensionsObject(raw, specVersion == SpecVersion110)
			if err != nil {
				if specVersion == SpecVersion100 {
					diagnostics = append(
						diagnostics,
						Diagnostic{Component: "manifest", Message: "ignored non-object extensions"},
					)
				} else {
					return manifest, diagnostics, fmt.Errorf("extensions: %w", err)
				}
			} else {
				manifest.Extensions = extensions
			}
		default:
			diagnostics = append(
				diagnostics,
				Diagnostic{Component: "manifest", Message: fmt.Sprintf("ignored unknown field %q", key)},
			)
		}
	}
	if !ValidName(manifest.Name) {
		return manifest, diagnostics, fmt.Errorf("invalid plugin name %q", manifest.Name)
	}
	return manifest, diagnostics, nil
}

// parseExtensionsObject validates an extensions map. When strictValues is true
// (Agent Plugins 1.1.0 §8.1), every namespace member value must be a JSON
// object while its contents remain unvalidated.
func parseExtensionsObject(raw json.RawMessage, strictValues bool) (map[string]json.RawMessage, error) {
	extensions, err := object(raw)
	if err != nil {
		return nil, err
	}
	if strictValues {
		for _, ns := range sortedKeys(extensions) {
			if _, err := object(extensions[ns]); err != nil {
				return nil, fmt.Errorf("namespace %q: %w", ns, err)
			}
		}
	}
	return extensions, nil
}
