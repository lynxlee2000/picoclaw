// Package surface maps A2UI Basic and PicoClaw catalog components directly to MyGo.
package surface

import (
	"github.com/egoist/mygo/ui"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/a2ui"
)

type State struct {
	id, revision string
	components   map[string]a2ui.Component
	data         props
	widgets      map[string]*widget
}

func (s *State) Update(item *a2ui.Surface) {
	if item == nil {
		*s = State{}
		return
	}
	if item.SurfaceID == s.id && item.Revision == s.revision && s.components != nil {
		return
	}
	*s = State{id: item.SurfaceID, revision: item.Revision, components: map[string]a2ui.Component{}, widgets: map[string]*widget{}, data: item.DataModel()}
	if s.data == nil {
		s.data = props{}
	}
	for _, d := range item.Components() {
		s.components[str(d["id"])] = d
	}
}

type WebHost interface {
	RenderWeb(*ui.Context, *a2ui.Surface, a2ui.Component, bool, func(string, any))
}
type Options struct {
	Media                                MediaReader
	InStage, Pending, ReadOnly, NoSelect bool
	OnOpenURL                            func(string)
	ImageSource                func(string) ui.ImageSource
	Item                       *a2ui.Surface
	OnAction                   func(client.Action)
	OnOpenStage                func()
	Web                        WebHost
}

func View(c *ui.Context, s *State, o Options) {
	if o.Item == nil {
		return
	}
	if s == nil {
		s = &State{}
	}
	s.Update(o.Item)
	t := c.Theme()
	frame := ui.Column(c.Key(o.Item.SurfaceID)).FillWidth().MinWidth(0)
	width, _ := c.Size()
	if w := frame.LayoutBounds().W; w > 0 {
		width = w
	}
	r := renderer{s: s, o: o, t: t, width: width, accent: t.Accent}
	root := s.tree()
	if !o.InStage && o.OnOpenStage != nil {
		// Share the leading text row when present. Never overlay form controls
		// or web content on surfaces without a heading.
		heading := root
		for heading != nil && (heading.Type == "Card" || heading.Type == "Column") && len(heading.children) > 0 {
			heading = heading.children[0]
		}
		if heading != nil && (heading.Type == "Text" || heading.Type == "Hero") {
			r.heading = heading
		}
	}
	frame.Disabled(o.ReadOnly).DimDisabled(false).Gap(t.Space(1)).Children(func() {
		if root == nil {
			ui.Text(c, locales.In(c.Locale()).ChatCardUnavailable()).Role(ui.RoleAlert)
			return
		}
		if !o.InStage && o.OnOpenStage != nil && r.heading == nil {
			ui.Row(c).FillWidth().Justify(ui.End).Children(func() { r.expand(c) })
		}
		r.render(c, root)
	})
}

func (r renderer) expand(c *ui.Context) {
	if message.Action(c.Key("expand"), "expand", locales.In(c.Locale()).StageOpen(), false) {
		r.o.OnOpenStage()
	}
}
