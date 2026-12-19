// Package genui renders native presentation rows, shared with the expanded Stage.
package genui

import (
	"fmt"
	"maps"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/locales"
	model "github.com/sipeed/picoclaw/pkg/genui"
)

// State belongs to one mounted presentation. DataEditor path-copies nested values,
// so local writes never change the immutable item used by reset or replay.
type State struct {
	item      *model.Item
	id        string
	rev       uint64
	doc       model.CardDoc
	edit      *model.DataEditor
	widgets   map[string]*widget
	checked   bool
	thumbnail Thumbnail
}

func (s *State) Update(i *model.Item) {
	if i == nil {
		*s = State{}
		return
	}
	if s.item == nil || s.id != i.InstanceID || s.rev != i.Revision || s.edit == nil && i.Card != nil {
		*s = State{id: i.InstanceID, rev: i.Revision, widgets: map[string]*widget{}}
		if i.Card != nil {
			s.doc = *i.Card
			s.doc.Data = maps.Clone(i.Card.Data)
			s.edit = model.NewDataEditor(&s.doc)
		}
	}
	s.item = i
}

// CanvasHost renders interactive HTML/SVG/Mermaid canvases directly inline in chat.
type CanvasHost interface {
	RenderInline(c *ui.Context, item model.Item, streaming bool, onExpand func())
}

type Options struct {
	InStage   bool
	OnOpenURL func(string)
	// ImageSource is a synchronous cache lookup. Leave nil for async netimage loading.
	ImageSource        func(string) ui.ImageSource
	Markdown           *markdown.Options
	Item               *model.Item
	Fallback           string
	Pending, Streaming bool
	OnAction           func(model.ClientEvent)
	OnOpenStage        func()
	Canvas             CanvasHost
	Cache              *store.ThumbnailCache
	Dispatch           func(func())
}

func View(c *ui.Context, s *State, o Options) {
	i := o.Item
	if i == nil {
		return
	}
	t, l := c.Theme(), locales.In(c.Locale())
	if s == nil {
		s = &State{}
	}
	s.Update(i)
	// Inline live Canvases own their own visual chrome (frameless, zero nested borders).
	if i.Canvas != nil && o.Canvas != nil && i.Canvas.Placement != model.PlacementStage {
		ui.Column(c.Key(i.InstanceID)).FillWidth().MinWidth(0).Children(func() {
			o.Canvas.RenderInline(c, *i, o.Streaming, o.OnOpenStage)
		})
		return
	}
	// Key strictly by InstanceID (never Revision) so streaming preview updates
	// and live patches mutate in-place without remounting or flickering.
	frame := ui.Column(c.Key(i.InstanceID)).FillWidth().MinWidth(0)
	width, _ := c.Size()
	if w := frame.LayoutBounds().W; w > 0 {
		width = w
	}
	pad := t.Space(4)
	if width < t.Rem(28) || s.doc.Compact {
		pad = t.Space(3)
	}
	r := renderer{s, o, t, width - 2*pad, t.Accent}
	r.accent = r.color(s.doc.Accent)
	r.surface(frame, s.doc.Surface)
	if s.doc.Surface != "plain" {
		frame.Shadow(0, 2, 10, 0, ui.RGBA(0, 0, 0, .055))
	}
	if !o.Streaming {
		pose := ui.Pose{}
		entered := ui.Local(frame, "entered", func() bool { return false })
		if !*entered {
			*entered = true
			pose = ui.Pose{Y: 5, Fade: .8}
			c.Invalidate()
		}
		frame.AnimatePose(pose, ui.Snappy)
	}
	frame.Padding(pad).Gap(t.Space(3)).Children(func() {
		if i.Canvas != nil {
			CanvasEntryCard(c, s, o)
			return
		}
		expand := o.OnOpenStage != nil && !o.InStage && !o.Streaming
		if i.Title != "" || expand {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, i.Title).Grow(1).MinWidth(0).FontWeight(650)
				if expand && ui.Button(c, "↗").Label(l.StageOpen()).Tooltip(l.StageOpen()).Clicked() {
					o.OnOpenStage()
				}
			})
		}
		if i.Card != nil {
			r.renderAll(c, s.tree().children)
		} else if o.Fallback != i.Title {
			ui.Text(c, o.Fallback).Selectable()
		}
	})
}
func CanvasEntryCard(c *ui.Context, s *State, o Options) {
	t, i := c.Theme(), o.Item
	ui.Row(c).FillWidth().Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
		ui.Text(c, map[model.CanvasKind]string{"html": "</>", "svg": "◇", "mermaid": "⑂"}[i.Canvas.Kind]+" "+strings.ToUpper(string(i.Canvas.Kind))).Bold().TextColor(t.Accent).FontSize(t.Rem(.78)).Padding(4, 8).Background(t.Accent.Alpha(.1)).Radius(t.Radius)
		ui.Text(c, i.Title).Grow(1).SingleLine().Ellipsis("…").Bold()
		if o.OnOpenStage != nil && !o.InStage && !o.Streaming && ui.Button(c, locales.In(c.Locale()).StageOpen()).Clicked() {
			o.OnOpenStage()
		}
		if !o.Streaming {
			ui.Text(c, fmt.Sprintf("v%d", i.Revision)).Background(t.SurfaceHover).Radius(t.Radius).PaddingX(t.Space(2))
		}
	})
	if o.Streaming {
		ui.Row(c).Gap(t.Space(2)).Children(func() { ui.Spinner(c); ui.Text(c, locales.In(c.Locale()).StageBuilding()) })
		return
	}
	if s != nil && o.Cache != nil && o.Dispatch != nil {
		if img := s.thumbnail.Load(o.Cache, o.Dispatch, i.InstanceID, i.Revision, t.Dark); img != nil {
			preview := ui.ButtonBase(c).FillWidth().Radius(t.Radius).Clip().Border(1, t.Border).Children(func() { ui.Image(c, img).Fit(ui.Cover).FillWidth().Height(t.Rem(10)) })
			pose := ui.Pose{}
			if preview.Hovered() {
				pose.Y = -2
			}
			preview.AnimatePose(pose, ui.Snappy)
			if preview.Clicked() && o.OnOpenStage != nil {
				o.OnOpenStage()
			}
		}
	}
	summary := i.Canvas.Summary
	if summary == "" {
		summary = i.Fallback
	}
	if summary != "" && summary != i.Title {
		ui.Text(c, summary).TextColor(t.TextMuted)
	}
}

// Thumbnail retains a decoded preview only for the lifetime of its mounted view.
type Thumbnail struct {
	id              string
	rev, generation uint64
	dark, loading   bool
	image           ui.ImageSource
}

func (s *Thumbnail) Load(cache *store.ThumbnailCache, dispatch func(func()), id string, rev uint64, dark bool) ui.ImageSource {
	if s.id != id || s.rev != rev || s.dark != dark {
		*s = Thumbnail{id: id, rev: rev, dark: dark}
	}
	gen := cache.Generation(id, rev, dark) + 1
	if !s.loading && s.generation != gen && s.image == nil {
		s.loading = true
		go func() {
			b := cache.Read(id, rev, dark)
			var img ui.ImageSource
			if len(b) > 0 {
				img, _ = ui.DecodeImage(b)
			}
			dispatch(func() {
				if s.id == id && s.rev == rev && s.dark == dark {
					s.image, s.loading, s.generation = img, false, gen
				}
			})
		}()
	}
	return s.image
}
