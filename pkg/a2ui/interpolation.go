package a2ui

import (
	"math"
	"strconv"
	"strings"
)

// Only collection templates introduce a child scope. Check the parent array
// too, so a numeric property on an object isn't treated as an item index.
func (s *Surface) scopeIndex(scope string) (int, bool) {
	last := strings.LastIndexByte(scope, '/')
	if last < 0 {
		return 0, false
	}
	i, err := strconv.Atoi(scope[last+1:])
	if err != nil || i < 0 {
		return 0, false
	}
	parent, _ := GetPointer(s.Data, scope[:last])
	items, ok := parent.([]any)
	return i, ok && i < len(items)
}

// Interpolation builds the same small expression objects as wire bindings.
// Never interpret a value read from the data model as another expression.
func (e *evaluation) interpolate(tpl, scope, catalog string, depth int) string {
	var out strings.Builder
	for {
		start := strings.Index(tpl, "${")
		if start == -1 {
			if out.Len()+len(tpl) > MaxDataBytes {
				return ""
			}
			out.WriteString(tpl)
			return out.String()
		}
		if out.Len()+start > MaxDataBytes || e.remaining == 0 || depth >= MaxRenderDepth {
			return ""
		}
		if start > 0 && tpl[start-1] == '\\' {
			out.WriteString(tpl[:start-1])
			out.WriteString("${")
			tpl = tpl[start+2:]
			continue
		}
		out.WriteString(tpl[:start])
		tpl = tpl[start+2:]
		parser := expression{src: tpl, catalog: catalog, budget: e.remaining}
		node, ok := parser.binding(depth)
		e.remaining = parser.budget
		if !ok {
			return ""
		}
		replacement := valueToString(e.resolve(node, scope, depth))
		if out.Len()+len(replacement) > MaxDataBytes {
			return ""
		}
		out.WriteString(replacement)
		tpl = parser.src
	}
}

type expression struct {
	src     string
	catalog string
	budget  int
}

func (p *expression) take(prefix string) bool {
	p.src = strings.TrimLeft(p.src, " \n\r\t")
	rest, ok := strings.CutPrefix(p.src, prefix)
	if ok {
		p.src = rest
	}
	return ok
}

// binding parses the contents of ${...}, including calls with named arguments
// such as ${formatCurrency(value:${price}, currency:'USD')}.
func (p *expression) binding(depth int) (any, bool) {
	if depth >= MaxRenderDepth || p.budget <= 0 {
		return nil, false
	}
	p.budget--
	end := strings.IndexAny(p.src, "(}")
	if end < 0 {
		return nil, false
	}
	key := strings.TrimSpace(p.src[:end])
	if key == "" {
		return nil, false
	}
	if p.src[end] == '}' {
		p.src = p.src[end+1:]
		return map[string]any{"@path": key}, true
	}
	p.src = p.src[end+1:]
	args := make(map[string]any)
	for !p.take(")") {
		name, rest, ok := strings.Cut(p.src, ":")
		name = strings.TrimSpace(name)
		if !ok || name == "" || len(name) > MaxIDBytes || p.budget <= 0 {
			return nil, false
		}
		p.budget--
		p.src = rest
		v, ok := p.argument(depth + 1)
		if !ok {
			return nil, false
		}
		args[name] = v
		if !p.take(",") {
			if !p.take(")") {
				return nil, false
			}
			break
		}
	}
	return map[string]any{"@call": key, "args": args, "catalogId": p.catalog}, p.take("}")
}

func (p *expression) argument(depth int) (any, bool) {
	if p.take("${") {
		return p.binding(depth)
	}
	if len(p.src) == 0 {
		return nil, false
	}
	if quote := p.src[0]; quote == '\'' || quote == '"' {
		var b strings.Builder
		for i := 1; i < len(p.src); i++ {
			if p.src[i] == quote {
				p.src = p.src[i+1:]
				return b.String(), true
			}
			if p.src[i] == '\\' && i+1 < len(p.src) {
				i++
			}
			b.WriteByte(p.src[i])
		}
		return nil, false
	}
	end := strings.IndexAny(p.src, ",)")
	if end < 0 {
		return nil, false
	}
	token := strings.TrimSpace(p.src[:end])
	p.src = p.src[end:]
	switch token {
	case "true", "false":
		return token == "true", true
	default:
		n, err := strconv.ParseFloat(token, 64)
		return n, err == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
	}
}
