package chat

import (
	"errors"
	"slices"
	"strings"
	"unicode"

	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/composer"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// The Gateway supplies the catalog. The editor only reads snapshots of it.
type source struct {
	composer.Provider
	trigger         rune
	title           func(locales.Messages) string
	remote          bool
	inline          func(id string) string
	loading, failed bool
}

func (s *source) localize(connected bool, l locales.Messages) {
	if s.title != nil {
		s.Title = s.title(l)
	}
	switch {
	case !connected:
		s.Status = l.ComposerOffline()
	case s.loading:
		s.Status = l.ComposerLoading()
	case s.failed:
		s.Status = l.ComposerLoadFailed()
	default:
		s.Status = ""
	}
}

// Each registration declares its trigger, picker behavior and Gateway adapter.
// An inline source supplies the textual form of a resolved ID. Commands and
// skills use the Gateway's special beginning-of-message syntax instead.
type catalog []*source

func newCatalog() catalog {
	return catalog{
		{
			trigger: '@', title: locales.Messages.ComposerFiles, remote: true,
			Provider: composer.Provider{Kind: "file"},
			inline:   protocol.FileReference,
		},
		{
			trigger: '$', title: locales.Messages.ComposerSkills, remote: true,
			Provider: composer.Provider{Kind: "skill", Accept: skillQuery},
		},
		{
			trigger: '/', title: locales.Messages.ComposerCommands, remote: true,
			Provider: composer.Provider{Kind: "command", StartOnly: true,
				Accept: func(q string) bool { return !strings.Contains(q, "/") }},
		},
	}
}

func skillQuery(q string) bool {
	// Leave prices and inline math alone. Plugin skills can be namespaced.
	for i, r := range q {
		if !unicode.IsLetter(r) && r != '_' && !(i > 0 && (unicode.IsDigit(r) || strings.ContainsRune(".-:", r))) {
			return false
		}
	}
	return true
}

func (c catalog) editor(scope string) *composer.Composer {
	input := composer.New(scope)
	for _, s := range c {
		input.Register(s.trigger, &s.Provider)
	}
	return input
}

func (c catalog) lookup(kind string) *source {
	for _, s := range c {
		if s.Kind == kind {
			return s
		}
	}
	return nil
}

func (p *Pane) refresh(clearExisting bool) {
	if p.cancelLoad != nil {
		p.cancelLoad()
	}
	if clearExisting {
		for _, src := range p.catalog {
			if src.remote {
				src.Items, src.loading, src.failed = nil, p.gateway.Available(), false
			}
		}
	}
	if !p.gateway.Available() {
		return
	}
	p.cancelLoad = p.store.LoadCatalog(p.ctx, p.gateway, func(update store.CatalogUpdate) {
		src := p.catalog.lookup(update.Kind)
		if src == nil || !src.remote {
			return
		}
		items := make([]composer.Item, len(update.Items))
		for i, item := range update.Items {
			items[i] = composer.Item{
				ID:      item.ID,
				Label:   item.Label,
				Detail:  item.Detail,
				Caption: item.Caption,
				Icon:    icons.DecodeLogo(item.Logo),
			}
		}
		src.Items = items
		src.loading, src.failed = false, update.Err != nil
	})
}

// prompt adapts explicit selections to PicoClaw's existing wire format.
// Files already live on the Gateway. Keep their paths in place and collect
// selected skills in first-occurrence order into one /use command.
func (c catalog) prompt(input *composer.Composer, d composer.Draft, quote string, l locales.Messages) (string, error) {
	var b strings.Builder
	var command string
	var selected []string
	for i, part := range d {
		if part.Ref == nil {
			b.WriteString(part.Text)
			continue
		}
		r, ok := input.Resolve(*part.Ref)
		if !ok {
			return "", errors.New(l.ComposerUnavailable())
		}
		switch r.Kind {
		case "command":
			if i != 0 {
				return "", errors.New(l.ComposerCommandConflict())
			}
			command = "/" + r.ID
		case "skill":
			if !slices.Contains(selected, r.ID) {
				selected = append(selected, r.ID)
			}
			// Leading skill chips act as directives. Once the user has begun
			// a sentence, preserve each mention where it was placed so that
			// instructions for different skills still have a subject.
			before := strings.TrimSpace(b.String())
			if command == "" && strings.EqualFold(before, protocol.UseCommand) {
				command = protocol.UseCommand
				b.Reset()
			} else if before != "" {
				b.WriteString(r.Trigger + r.ID)
			}
		default:
			s := c.lookup(r.Kind)
			if s == nil || s.inline == nil {
				return "", errors.New(l.ComposerUnavailable())
			}
			b.WriteString(s.inline(r.ID))
		}
	}
	text, ok := protocol.ChatText(command, selected, quote, b.String())
	if !ok {
		return "", errors.New(l.ComposerCommandConflict())
	}
	return text, nil
}
