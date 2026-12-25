package modelregistry

import (
	"context"
	"errors"

	"github.com/sipeed/picoclaw/pkg/config"
)

// MetadataSource publishes an index keyed by upstream model ID. A source
// never receives account identity, credentials, the endpoint or the protocol.
type MetadataSource interface {
	Name() string
	Catalog(context.Context) (Catalog, error)
}

type Discovery []MetadataSource

// Discover performs I/O before the configuration transaction. A failed source
// contributes no updates, so an outage cannot erase previously saved evidence.
func (sources Discovery) Discover(ctx context.Context) (Catalogs, error) {
	var failures error
	result := Catalogs{}
	for _, source := range sources {
		catalog, err := source.Catalog(ctx)
		if err != nil {
			failures = errors.Join(failures, err)
		} else if len(catalog) > 0 {
			result[source.Name()] = catalog
		}
	}
	return result, failures
}

// Catalog is an immutable snapshot indexed by exact upstream model ID.
type Catalog map[string]config.ModelMetadata

// Catalogs keeps sources independent so partial refreshes preserve prior data.
type Catalogs map[string]Catalog

func (catalogs Catalogs) Apply(m *config.RegisteredModel) bool {
	found := false
	for name, catalog := range catalogs {
		if metadata, ok := catalog[m.UpstreamID]; ok {
			if m.Discovered == nil {
				m.Discovered = map[string]config.ModelMetadata{}
			}
			metadata.Fill(m.Discovered[name])
			m.Discovered[name] = metadata
			found = true
		}
	}
	return found
}
