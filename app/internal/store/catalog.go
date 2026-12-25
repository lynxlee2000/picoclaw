package store

import (
	"context"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"github.com/sipeed/picoclaw/app/internal/client"
)

type CatalogItem struct {
	ID, Label, Detail, Caption string
	Logo                       []byte
}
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
		load func(context.Context, *client.GatewayClient, func([]CatalogItem, error))
	}{
		{"file", wrapCatalogLoader(workspaceFiles)},
		{"skill", loadSkills},
		{"command", wrapCatalogLoader(commands)},
	} {
		go func() {
			g, work, release, err := s.connection(ctx, ref)
			if err != nil {
				if ctx.Err() == nil {
					s.dispatchUI(ctx, func() { receive(CatalogUpdate{Kind: source.kind, Err: err}) })
				}
				return
			}
			defer release()
			source.load(work, g, func(items []CatalogItem, err error) {
				if work.Err() != nil {
					if ctx.Err() == nil {
						s.dispatchUI(ctx, func() { receive(CatalogUpdate{Kind: source.kind, Err: errGatewayDisconnected}) })
					}
					return
				}
				s.dispatchResult(ctx, ref, func() {
					receive(CatalogUpdate{Kind: source.kind, Items: items, Err: err})
				}, func() {
					receive(CatalogUpdate{Kind: source.kind, Err: errGatewayDisconnected})
				})
			})
		}()
	}
	return cancel
}

func wrapCatalogLoader(fn func(context.Context, *client.GatewayClient) ([]CatalogItem, error)) func(context.Context, *client.GatewayClient, func([]CatalogItem, error)) {
	return func(ctx context.Context, g *client.GatewayClient, publish func([]CatalogItem, error)) {
		items, err := fn(ctx, g)
		publish(items, err)
	}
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

func loadSkills(ctx context.Context, g *client.GatewayClient, publish func([]CatalogItem, error)) {
	list, err := g.ListSkills(ctx)
	if err != nil {
		publish(nil, err)
		return
	}
	type logoTarget struct {
		index int
		skill client.Skill
	}
	var items []CatalogItem
	var withLogo []logoTarget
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
		idx := len(items)
		items = append(items, CatalogItem{ID: name, Label: name, Detail: skill.Description})
		if skill.HasLogo {
			withLogo = append(withLogo, logoTarget{index: idx, skill: skill})
		}
	}
	if len(withLogo) == 0 {
		publish(items, nil)
		return
	}
	publish(slices.Clone(items), nil)

	logos := make([][]byte, len(items))
	workers := min(4, len(withLogo))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				if ctx.Err() != nil {
					return
				}
				i := int(next.Add(1) - 1)
				if i >= len(withLogo) {
					return
				}
				target := withLogo[i]
				if data, err := g.SkillLogo(ctx, target.skill); err == nil && len(data) > 0 && ctx.Err() == nil {
					logos[target.index] = data
				}
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return
	}
	updated := false
	for _, target := range withLogo {
		if len(logos[target.index]) > 0 {
			items[target.index].Logo = logos[target.index]
			updated = true
		}
	}
	if updated {
		publish(items, nil)
	}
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
