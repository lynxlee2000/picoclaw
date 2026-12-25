package config

import (
	"fmt"
	"strings"
)

const (
	ProviderSortPrice      = "price"
	ProviderSortThroughput = "throughput"
	ProviderSortLatency    = "latency"

	ToolSchemaTransformOff    = ""
	ToolSchemaTransformSimple = "simple"
)

// NormalizeProviderSort validates and canonicalizes an OpenRouter provider
// routing sort value. An empty value means "leave the provider default".
func NormalizeProviderSort(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", nil
	case ProviderSortPrice:
		return ProviderSortPrice, nil
	case ProviderSortThroughput:
		return ProviderSortThroughput, nil
	case ProviderSortLatency:
		return ProviderSortLatency, nil
	default:
		return "", fmt.Errorf(
			"provider_sort must be one of: %s, %s, %s",
			ProviderSortPrice,
			ProviderSortThroughput,
			ProviderSortLatency,
		)
	}
}

// NormalizeToolSchemaTransform resolves user-facing aliases to a canonical
// transform mode. Empty values and explicit "off"-style values disable schema
// transformation.
func NormalizeToolSchemaTransform(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "off", "none", "native":
		return ToolSchemaTransformOff, nil
	case "simple", "basic", "strict", "flat":
		return ToolSchemaTransformSimple, nil
	default:
		return "", fmt.Errorf("unsupported tool_schema_transform %q (supported: off, simple)", raw)
	}
}
