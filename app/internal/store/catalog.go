package store

import (
	"context"
	"io/fs"
	"path"
	"strings"
	"unicode"

	"github.com/sipeed/picoclaw/app/internal/client"
)

type CatalogItem struct{ ID, Label, Detail, Caption string }
type CatalogUpdate struct {
	Kind  string
	Items []CatalogItem
	Err   error
}

// LoadCatalog publishes independent sections so a failed skill or command
// request cannot hide the workspace. Canceling retires queued UI updates too.
func (s *AppStore) LoadCatalog(parent context.Context, ref GatewayRef, receive func(CatalogUpdate)) context.CancelFunc {
	ctx, cancel := context.WithCancel(parent)
	for _, source := range []struct {
		kind string
		load func(context.Context, *client.GatewayClient) ([]CatalogItem, error)
	}{{"file", workspaceFiles}, {"skill", skills}, {"command", commands}} {
		go func() {
			g, work, release, err := s.connection(ctx, ref)
			if err != nil {
				if ctx.Err() == nil {
					s.dispatchResult(ctx, ref, func() { receive(CatalogUpdate{Kind: source.kind, Err: err}) })
				}
				return
			}
			defer release()
			items, err := source.load(work, g)
			if work.Err() == nil {
				s.dispatchResult(ctx, ref, func() { receive(CatalogUpdate{Kind: source.kind, Items: items, Err: err}) })
			} else if ctx.Err() == nil {
				s.dispatchResult(ctx, ref, func() { receive(CatalogUpdate{Kind: source.kind, Err: work.Err()}) })
			}
		}()
	}
	return cancel
}

func workspaceFiles(ctx context.Context, g *client.GatewayClient) ([]CatalogItem, error) {
	names, err := g.ListWorkspaceFiles(ctx)
	if err != nil {
		return nil, err
	}
	var items []CatalogItem
	seen := make(map[string]bool)
	for _, name := range names {
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\[]\r\n") || seen[name] {
			continue
		}
		seen[name] = true
		dir, base := path.Split(name)
		items = append(items, CatalogItem{ID: name, Label: base, Detail: dir, Caption: name})
	}
	return items, nil
}

func skills(ctx context.Context, g *client.GatewayClient) ([]CatalogItem, error) {
	list, err := g.ListSkills(ctx)
	if err != nil {
		return nil, err
	}
	var items []CatalogItem
	seen := make(map[string]bool)
	for _, skill := range list {
		if !skill.Enabled {
			continue
		}
		name := skill.Name
		if name == "" || strings.Contains(name, ",") || strings.IndexFunc(name, unicode.IsSpace) >= 0 ||
			seen[name] || strings.EqualFold(name, "clear") || strings.EqualFold(name, "off") {
			continue
		}
		seen[name] = true
		items = append(items, CatalogItem{ID: name, Label: name, Detail: skill.Description})
	}
	return items, nil
}

func commands(ctx context.Context, g *client.GatewayClient) ([]CatalogItem, error) {
	list, err := g.ListCommands(ctx)
	if err != nil {
		return nil, err
	}
	var items []CatalogItem
	seen := make(map[string]bool)
	for _, cmd := range list {
		name, ok := strings.CutPrefix(cmd.Command, "/")
		if !ok || name == "" || strings.IndexFunc(name, unicode.IsSpace) >= 0 || seen[name] {
			continue
		}
		seen[name] = true
		detail := strings.TrimSpace(cmd.ArgHint + "  " + cmd.Description)
		items = append(items, CatalogItem{ID: name, Label: name, Detail: detail})
	}
	return items, nil
}
