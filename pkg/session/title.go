package session

import (
	"github.com/sipeed/picoclaw/pkg/memory"
)

// TitleStore atomically claims a preview and accepts a generated title only
// while that claim is current. A reset invalidates any outstanding claim.
type TitleStore interface {
	BeginSessionTitle(key, preview string, generate bool) (request string, started bool, err error)
	FinishSessionTitle(key, request, title string) (changed bool, err error)
}

func (b *JSONLBackend) BeginSessionTitle(key, preview string, generate bool) (string, bool, error) {
	store, ok := b.store.(TitleStore)
	if !ok {
		return "", false, nil
	}
	return store.BeginSessionTitle(b.ResolveSessionKey(key), preview, generate)
}

func (b *JSONLBackend) FinishSessionTitle(key, request, title string) (bool, error) {
	store, ok := b.store.(TitleStore)
	if !ok {
		return false, nil
	}
	return store.FinishSessionTitle(b.ResolveSessionKey(key), request, title)
}

// Title applies the same precedence to lists, search and session detail.
// A caller reading legacy files can supply a preview from the visible rows.
func Title(meta memory.SessionMeta, preview string) string {
	if meta.ForkTitle != "" {
		return meta.ForkTitle
	}
	if meta.Title != "" {
		return meta.Title
	}
	if meta.Preview != "" {
		return meta.Preview
	}
	return preview
}
