package genui

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/app/locales"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	model "github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/genui/expr"
)

type props = map[string]any

func obj(x any) props  { v, _ := x.(props); return v }
func list(x any) []any { v, _ := x.([]any); return v }
func str(x any) string {
	if x == nil {
		return ""
	}
	return fmt.Sprint(x)
}
func yes(x any) bool { v, _ := x.(bool); return v }
func num(x any, d float64) float64 {
	v, e := strconv.ParseFloat(str(x), 64)
	if e != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return d
	}
	return v
}
func resolve(s expr.Scope, x any) any {
	switch a := x.(type) {
	case props:
		if a["@"] == nil && a["$"] == nil {
			m := props{}
			for k, v := range a {
				m[k] = resolve(s, v)
			}
			return m
		}
	case []any:
		r := make([]any, len(a))
		for i, v := range a {
			r[i] = resolve(s, v)
		}
		return r
	}
	v, _ := s.Resolve(x)
	return v
}

type widget struct {
	scroll               ui.ScrollState
	open, dirty, invalid bool
	percent              float32
	expanded             map[string]*bool
	active               any
	table                *ui.ListState
	sort                 ui.SortOrder
	index                int
	text, search, last   string
	date                 time.Time
	svg                  *ui.SVG
	code                 *editor.State
	diff                 *editor.DiffState
	path                 string
}
type node struct {
	model.Node
	p        props
	key      string
	scope    expr.Scope
	w        *widget
	children []*node
	sections [][]*node
	minimum  float32
}

func (n *node) s(k string) string { return str(n.p[k]) }
func (n *node) value() any        { v, _ := expr.Get(n.scope.Data, n.s("path")); return v }
func (s *State) tree() *node {
	// Bound the expanded tree as nested each loops multiply the document size.
	budget := 2048
	var expand func(model.Node, string, expr.Scope) []*node
	expand = func(d model.Node, key string, sc expr.Scope) (out []*node) {
		if budget <= 0 {
			return
		}
		budget--
		if d.Each != "" {
			a, _ := expr.Get(sc.Data, d.Each)
			d.Each = ""
			for j, v := range list(a) {
				if budget <= 0 {
					break
				}
				sc.Item = v
				sc.Index = j
				out = append(out, expand(d, fmt.Sprintf("%s:%d", key, j), sc)...)
			}
			return
		}
		if d.Filter != nil && !yes(resolve(sc, d.Filter)) || d.Visible != nil && !yes(resolve(sc, d.Visible)) {
			return
		}
		n := &node{Node: d, key: key, scope: sc, p: obj(resolve(sc, d.Props)), w: s.widgets[key]}
		if n.w == nil {
			n.w = &widget{open: yes(n.p["open"]), path: n.s("path")}
			s.widgets[key] = n.w
		}
		if binding := obj(d.Props["open"]); binding != nil && n.s("path") == "" {
			if path, ok := binding["@"].(string); ok && strings.HasPrefix(path, "/") {
				n.p["path"] = path
			} else {
				n.w.open = yes(n.p["open"])
			}
		}
		if n.s("path") != "" && n.value() != nil {
			switch d.Type {
			case "Tabs":
				n.w.index = int(num(n.value(), 0))
			case "Modal", "Collapsible", "Popover":
				n.w.open = yes(n.value())
			}
		}
		if d.Type == "Accordion" && n.s("path") != "" {
			n.w.active = n.value()
		}
		for j, ch := range d.Children {
			children := expand(ch, fmt.Sprintf("%s/%d", key, j), sc)
			if d.Type == "Accordion" {
				// Keep each header paired with its original child even when hidden or repeated.
				n.sections = append(n.sections, children)
				if items := list(n.p["items"]); j >= len(items) || !n.sectionOpen(itemValue(obj(items[j]), "id", j)) {
					continue
				}
			}
			n.children = append(n.children, children...)
		}
		if d.Type == "Tabs" {
			n.w.index = max(0, min(n.w.index, len(n.children)-1))
		}
		return []*node{n}
	}
	return &node{children: expand(s.doc.Root, "root", expr.Scope{Data: s.doc.Data})}
}
func (n *node) problem() string {
	if yes(n.p["disabled"]) {
		return ""
	}
	if n.w.invalid {
		return "Invalid number"
	}
	for _, ch := range n.Checks {
		m := obj(ch)
		test := ch
		for _, k := range []string{"condition", "expr", "test", "check", "valid"} {
			if v, ok := m[k]; ok {
				test = v
				break
			}
		}
		if x, ok := test.(string); ok {
			if x == "required" || x == "email" {
				x = x + "(" + n.s("path") + ")"
			}
			test = props{"$": x}
		}
		if !yes(resolve(n.scope, test)) {
			if msg := str(resolve(n.scope, m["message"])); msg != "" {
				return msg
			}
			return "Invalid value"
		}
	}
	return ""
}
func (n *node) valid() bool {
	if n.w != nil && n.problem() != "" {
		return false
	}
	if (n.Type == "Modal" || n.Type == "Collapsible" || n.Type == "Popover") && !n.w.open {
		return true
	}
	for j, ch := range n.children {
		if n.Type == "Tabs" && j != n.w.index {
			continue
		}
		if !ch.valid() {
			return false
		}
	}
	return true
}

type renderer struct {
	s      *State
	o      Options
	t      *ui.Theme
	width  float32
	accent ui.Color
}

func (r renderer) set(c *ui.Context, path string, v any) bool {
	if path == "" {
		return false
	}
	if err := r.s.edit.SetData(path, v); err != nil {
		c.Toast(locales.In(c.Locale()).CardEditFailed())
		return false
	}
	c.Invalidate()
	return true
}

func (r renderer) change(c *ui.Context, n *node, path string, v any) {
	if r.set(c, path, v) {
		n.w.dirty = true
		r.act(c, n, n.Action)
	}
}
func (r renderer) open(c *ui.Context, url string) {
	if u := model.LinkURL(url); u != "" {
		if r.o.OnOpenURL != nil {
			r.o.OnOpenURL(u)
		} else {
			c.OpenURL(u)
		}
	}
}
func (r renderer) act(c *ui.Context, n *node, a *model.Action) {
	if a == nil || r.o.Streaming {
		return
	}
	s := r.s
	sc := n.scope
	sc.Data = s.doc.Data
	v, _ := expr.Get(sc.Data, a.Path)
	switch a.Type {
	case "batch":
		for j := range a.Actions {
			r.act(c, n, &a.Actions[j])
		}
	case "set":
		r.set(c, a.Path, resolve(sc, a.Value))
	case "toggle":
		r.set(c, a.Path, !yes(v))
	case "inc":
		by := a.By
		if by == 0 {
			by = 1
		}
		x := num(v, 0) + by
		if a.Min != nil {
			x = max(x, *a.Min)
		}
		if a.Max != nil {
			x = min(x, *a.Max)
		}
		r.set(c, a.Path, x)
	case "reset":
		x, _ := expr.Get(s.item.Card.Data, a.Path)
		if a.Path == "" {
			s.doc.Data = s.item.Card.Data
			s.widgets = map[string]*widget{}
			s.checked = false
			c.Invalidate()
		} else {
			r.set(c, a.Path, x)
			for _, w := range s.widgets {
				if w.path == a.Path || strings.HasPrefix(w.path, a.Path+"/") {
					w.dirty = false
					w.invalid = false
					if w.code == nil && w.diff == nil {
						w.last = ""
						w.text = ""
					}
				}
			}
		}
	case "openUrl":
		r.open(c, str(resolve(sc, a.URL)))
	case "openStage":
		if r.o.OnOpenStage != nil {
			r.o.OnOpenStage()
		}
	case "submit":
		if r.o.Pending || r.o.OnAction == nil {
			return
		}
		if a.Validate {
			s.checked = true
			c.Invalidate()
			if !s.tree().valid() {
				return
			}
		}
		i := r.o.Item
		payload := obj(resolve(sc, a.Payload))
		if b, err := json.Marshal(payload); err != nil || len(b) > model.MaxActionPayloadBytes {
			c.Toast(locales.In(c.Locale()).CardEditFailed())
			return
		}
		r.o.OnAction(model.ClientEvent{Kind: i.Kind, ID: i.ID, InstanceID: i.InstanceID, Revision: i.Revision, Name: a.Event, Payload: payload, UserMessage: str(resolve(sc, a.UserMessage))})
	}
}
