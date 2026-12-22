package surface

import (
	"fmt"
	"math"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/a2ui"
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
func yes(x any) bool {
	if m := obj(x); m != nil {
		x = m["valid"]
	}
	v, _ := x.(bool)
	return v
}
func num(x any, d float64) float64 {
	v, e := strconv.ParseFloat(str(x), 64)
	if e != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return d
	}
	return v
}

type widget struct {
	scroll               ui.ScrollState
	open, dirty, invalid bool
	percent, ratio       float32
	expanded             map[string]*bool
	active               any
	table                *ui.ListState
	sort                 ui.SortOrder
	index                int
	text, search, last   string
	date                 time.Time
	svg                  *ui.SVG
	shapes               []any
	code                 *editor.State
	diff                 *editor.DiffState
	path                 string
}

type renderer struct {
	heading *node
	s       *State
	o       Options
	t       *ui.Theme
	width   float32
	accent  ui.Color
}

// scope is the binding context of one template instantiation. Component IDs
// stay on the wire; keys distinguish multiple instances of a repeated child.
type scope struct {
	data   props
	item   any
	index  int
	prefix string
}

func (sc scope) pointer(path string) string {
	if strings.HasPrefix(path, "/") {
		return path
	}
	if path == "" || path == "." {
		return sc.prefix
	}
	return sc.prefix + "/" + path
}
func (sc scope) lookup(path string) any {
	if sc.item != nil && !strings.HasPrefix(path, "/") {
		if path == "" || path == "." {
			return sc.item
		}
		return a2ui.Resolve(obj(sc.item), "/"+path)
	}
	return a2ui.Resolve(sc.data, sc.pointer(path))
}

var substitutions = regexp.MustCompile(`\$\{([^{}]+)\}`)

func resolve(sc scope, x any) any {
	switch v := x.(type) {
	case []any:
		out := make([]any, len(v))
		for j, k := range v {
			out[j] = resolve(sc, k)
		}
		return out
	case props:
		if path, ok := v["@path"].(string); ok {
			return sc.lookup(path)
		}
		if op, ok := v["@call"].(string); ok {
			args := obj(resolve(sc, v["args"]))
			value := args["value"]
			s := str(value)
			switch op {
			case "@index":
				return sc.index + int(num(args["offset"], 0))
			case "required":
				return value != nil && s != "" && (list(value) == nil || len(list(value)) > 0)
			case "email":
				a, e := mail.ParseAddress(s)
				return e == nil && a.Address == s
			case "regex":
				pattern := str(args["pattern"])
				if len(pattern) > 4096 {
					return false
				}
				ok, _ := regexp.MatchString(pattern, s)
				return ok
			case "length", "numeric":
				n := num(value, math.NaN())
				if op == "length" {
					n = float64(utf8.RuneCountInString(s))
					if a := list(value); a != nil {
						n = float64(len(a))
					}
				}
				return n >= num(args["min"], math.Inf(-1)) && n <= num(args["max"], math.Inf(1))
			case "formatString":
				return substitutions.ReplaceAllStringFunc(s, func(part string) string { return str(sc.lookup(part[2 : len(part)-1])) })
			case "formatNumber", "formatCurrency":
				places := -1
				if op == "formatCurrency" {
					places = 2
				}
				number := strconv.FormatFloat(num(value, 0), 'f', int(max(-1, min(12, num(args["decimals"], float64(places))))), 64)
				if op == "formatCurrency" {
					return str(args["currency"]) + " " + number
				}
				return number
			case "formatDate":
				d, e := time.Parse(time.RFC3339, s)
				if e != nil {
					d, e = time.Parse(time.DateOnly, s)
				}
				if e != nil {
					return ""
				}
				return d.Format(strings.NewReplacer("yyyy", "2006", "yy", "06", "MMMM", "January", "MMM", "Jan", "MM", "01", "M", "1", "dd", "02", "d", "2", "EEEE", "Monday", "E", "Mon", "HH", "15", "hh", "03", "h", "3", "mm", "04", "ss", "05", "a", "PM").Replace(str(args["format"])))
			case "pluralize":
				if num(value, 0) == 1 && args["one"] != nil {
					return args["one"]
				}
				if num(value, 0) == 0 && args["zero"] != nil {
					return args["zero"]
				}
				return args["other"]
			case "and", "or":
				for _, x := range list(args["values"]) {
					if yes(x) == (op == "or") {
						return op == "or"
					}
				}
				return op == "and"
			case "not":
				return !yes(value)
			}
			return nil
		}
		out := make(props, len(v))
		for key, k := range v {
			out[key] = resolve(sc, k)
		}
		return out
	}
	return x
}

type node struct {
	p                     props
	Type, key             string
	Action, Accessibility props
	Weight                float64
	scope                 scope
	w                     *widget
	children              []*node
	sections              [][]*node
}

func (n *node) s(k string) string { return str(n.p[k]) }
func (n *node) value() any {
	if path := n.s("path"); path != "" {
		return a2ui.Resolve(n.scope.data, path)
	}
	return n.p["value"]
}
func (n *node) problem() string {
	if n.w.invalid {
		return "Invalid number"
	}
	for _, x := range list(n.p["@checks"]) {
		m := obj(x)
		ok := m["condition"]
		if !yes(ok) {
			if str(m["message"]) != "" {
				return str(m["message"])
			}
			return "Invalid value"
		}
	}
	return ""
}

func (s *State) tree() *node {
	budget := 2048
	var visit func(string, string, scope, int) *node
	visit = func(id, key string, sc scope, depth int) *node {
		d := s.components[id]
		if d == nil || budget <= 0 || depth > 48 {
			return nil
		}
		budget--
		p := obj(resolve(sc, d))
		kind := str(d["component"])
		n := &node{Type: kind, key: key, scope: sc, p: p, Action: obj(d["action"]), Accessibility: obj(p["@accessibility"]), Weight: num(p["weight"], 0), w: s.widgets[key]}
		if n.w == nil {
			n.w = &widget{open: yes(p["open"])}
			s.widgets[key] = n.w
		}
		binding := d["value"]
		if kind == "Code" && obj(d["code"])["@path"] != nil {
			binding = d["code"]
		}
		if kind == "Diff" && obj(d["after"])["@path"] != nil {
			binding = d["after"]
		}
		if path, ok := obj(binding)["@path"].(string); ok {
			p["path"] = sc.pointer(path)
		}
		if path, ok := obj(d["selection"])["@path"].(string); ok {
			p["path"] = sc.pointer(path)
		}
		if path, ok := obj(d["open"])["@path"].(string); ok {
			p["path"] = sc.pointer(path)
		}
		switch kind {
		case "McpApp":
			bound := props{}
			for k, v := range obj(obj(d["data"])["paths"]) {
				bound[k] = sc.lookup(str(v))
			}
			p["boundData"] = bound
		case "Button", "Modal":
			k := "child"
			if kind == "Modal" {
				k = "trigger"
			}
			child := obj(resolve(sc, s.components[str(p[k])]))
			// A modal trigger may be a Button whose own child supplies the label.
			if kind == "Modal" && child["component"] == "Button" {
				child = obj(resolve(sc, s.components[str(child["child"])]))
			}
			if child["component"] == "Row" {
				var labels []string
				for _, id := range list(child["children"]) {
					part := obj(resolve(sc, s.components[str(id)]))
					switch part["component"] {
					case "Text":
						labels = append(labels, str(part["text"]))
					case "Icon":
						child["name"] = part["name"]
					}
				}
				child["text"] = strings.Join(labels, " ")
			}
			p["text"] = child["text"]
			p["icon"] = child["name"]
			p["triggerLabel"] = child["text"]
		case "Tabs":
			n.w.index = int(num(n.value(), float64(n.w.index)))
		case "Popover", "Collapsible":
			if n.s("path") != "" {
				n.w.open = yes(n.value())
			}
		case "Accordion":
			if n.s("path") != "" {
				n.w.active = n.value()
			}
		}
		add := func(child string, local scope) {
			j := len(n.children)
			ch := visit(child, fmt.Sprintf("%s/%d", key, j), local, depth+1)
			if ch != nil {
				n.children = append(n.children, ch)
				n.sections = append(n.sections, []*node{ch})
			}
		}
		switch kind {
		case "Card":
			add(n.s("child"), sc)
		case "Tabs":
			for _, tab := range list(p["tabs"]) {
				add(str(obj(tab)["child"]), sc)
			}
		case "Modal":
			add(n.s("content"), sc)
		default:
			for _, id := range list(p["children"]) {
				add(str(id), sc)
			}
			if tmpl := obj(d["children"]); tmpl != nil {
				path := str(tmpl["path"])
				for j, item := range list(sc.lookup(path)) {
					if budget <= 0 {
						break
					}
					add(str(tmpl["componentId"]), scope{sc.data, item, j, sc.pointer(path) + "/" + strconv.Itoa(j)})
				}
			}
		}
		if kind == "Tabs" {
			n.w.index = max(0, min(n.w.index, len(n.children)-1))
		}
		return n
	}
	return visit("root", "root", scope{data: s.data}, 0)
}

func (s *State) write(path string, v any) bool {
	next, err := a2ui.SetData(s.data, path, v)
	if err != nil {
		return false
	}
	s.data = next
	return true
}
func (r renderer) set(c *ui.Context, path string, v any) bool {
	if path == "" {
		return false
	}
	if !r.s.write(path, v) {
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
func safeURL(raw string) string {
	u, e := url.Parse(raw)
	if e == nil && u.Scheme == "mailto" && u.Opaque != "" && u.RawQuery == "" && u.Fragment == "" && !strings.Contains(u.Opaque, "%") && ui.SafeToOpen(raw) {
		address, err := mail.ParseAddress(u.Opaque)
		if err == nil && address.Address == u.Opaque {
			return raw
		}
	}
	if e != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || !ui.SafeToOpen(raw) {
		return ""
	}
	return raw
}
func (r renderer) open(c *ui.Context, raw string) {
	if u := safeURL(raw); !r.o.ReadOnly && u != "" {
		if r.o.OnOpenURL != nil {
			r.o.OnOpenURL(u)
		} else {
			c.OpenURL(u)
		}
	}
}
func (r renderer) act(c *ui.Context, n *node, a props) {
	if a == nil || r.o.ReadOnly {
		return
	}
	// Actions are gated only by checks on their source. Resolve again
	// after input changes, before the next frame rebuilds the tree.
	n.scope.data = r.s.data
	if n.scope.prefix != "" {
		n.scope.item = a2ui.Resolve(r.s.data, n.scope.prefix)
	}
	if raw := r.s.components[n.s("id")]["@checks"]; raw != nil {
		n.p["@checks"] = resolve(n.scope, raw)
	}
	if n.problem() != "" {
		n.w.dirty = true
		c.Invalidate()
		return
	}
	if fn := obj(a["functionCall"]); fn != nil {
		if fn["@call"] == "openUrl" {
			r.open(c, str(resolve(n.scope, obj(fn["args"])["url"])))
		}
		return
	}
	if r.o.Pending || r.o.OnAction == nil {
		return
	}
	event := obj(a["event"])
	if event == nil {
		return
	}
	r.o.OnAction(client.Action{SurfaceID: r.o.Item.SurfaceID, Revision: r.o.Item.Revision, Source: n.s("id"), CatalogID: n.s("@catalogId"), Name: str(event["name"]), UserMessage: str(resolve(n.scope, event["userMessage"])), Context: obj(resolve(n.scope, event["context"]))})
}
