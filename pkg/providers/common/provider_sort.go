package common

import "github.com/sipeed/picoclaw/pkg/config"

const (
	ProviderSortPrice      = config.ProviderSortPrice
	ProviderSortThroughput = config.ProviderSortThroughput
	ProviderSortLatency    = config.ProviderSortLatency
)

// NormalizeProviderSort validates and canonicalizes an OpenRouter provider
// routing sort value. An empty value means "leave the provider default".
func NormalizeProviderSort(raw string) (string, error) {
	return config.NormalizeProviderSort(raw)
}
