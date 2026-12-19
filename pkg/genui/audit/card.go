package audit

import (
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/genui/expr"
)

func AuditCard(doc *genui.CardDoc) []Finding {
	if doc == nil {
		return nil
	}
	missing := map[string]bool{}
	var nested, unfinished bool
	var out []Finding
	checkPath := func(path string, each bool) {
		if path == "" || each && (path == "@index" || path == "@item" || strings.HasPrefix(path, "@item/")) {
			return
		}
		if _, ok := expr.Get(doc.Data, path); !ok {
			missing[path] = true
		}
	}
	var scan func(any, bool)
	scan = func(v any, each bool) {
		visit := func(path string) { checkPath(path, each) }
		switch x := v.(type) {
		case string:
			unfinished = unfinished || todo.MatchString(x)
			_ = expr.VisitPaths(x, visit)
		case []any:
			for _, y := range x {
				scan(y, each)
			}
		case map[string]any:
			if x["@"] != nil || x["$"] != nil {
				if _, ok := x["default"]; !ok {
					_ = expr.VisitPaths(x, visit)
				}
				return
			}
			for k, y := range x {
				if k == "rowAction" {
					scanActionMap(y, each, visit, scan)
					continue
				}
				scan(y, each)
			}
		case *genui.Action:
			if x != nil {
				visit(x.Path)
				scan(x.Value, each)
				scan(x.Payload, each)
				scan(x.UserMessage, each)
				for i := range x.Actions {
					scan(&x.Actions[i], each)
				}
			}
		}
	}
	var walk func(genui.Node, int, bool)
	walk = func(n genui.Node, layers int, each bool) {
		if n.Each != "" {
			checkPath(n.Each, each)
			each = true
		}
		path, _ := n.Props["path"].(string)
		checkPath(path, each)
		if n.Type == "RangeSlider" {
			for _, key := range []string{"minPath", "maxPath"} {
				endpoint, _ := n.Props[key].(string)
				checkPath(endpoint, each)
			}
		}
		if n.Type == "Chart" && path != "" {
			if v, ok := expr.Get(doc.Data, path); ok && v != nil {
				valid := false
				switch x := v.(type) {
				case int:
					valid = x >= 0
				case float64:
					valid = x >= 0 && x == math.Trunc(x)
				}
				if !valid {
					out = append(out, Finding{"CARD_CHART_SELECTION", SeverityError, "Invalid chart selection at " + path, "Initialize the path to a zero-based index or null."})
				}
			}
		}
		if s, _ := n.Props["surface"].(string); s != "" && s != "plain" {
			layers++
		}
		nested = nested || layers > 2
		scan(n.Action, each || n.Type == "Table" || n.Type == "Tree" || n.Type == "Breadcrumbs")
		for _, v := range []any{n.Visible, n.Filter, n.Checks, n.Accessibility, n.Props} {
			scan(v, each)
		}
		for _, child := range n.Children {
			walk(child, layers, each)
		}
	}
	layers := 1
	if doc.Surface == "plain" {
		layers = 0
	}
	walk(doc.Root, layers, false)
	if len(missing) > 0 {
		out = append(out, Finding{"CARD_BROKEN_POINTER", SeverityError, "Missing bindings: " + strings.Join(slices.Sorted(maps.Keys(missing)), ", "), "Initialize these paths in card.data or correct the binding scope."})
	}
	if nested {
		out = append(out, Finding{"CARD_NESTED_SURFACES", SeverityWarning, "More than two bordered surfaces", "Use plain inner surfaces and spacing."})
	}
	if unfinished {
		out = append(out, placeholder())
	}
	return out
}

func scanActionMap(v any, each bool, visit func(string), scan func(any, bool)) {
	m, ok := v.(map[string]any)
	if !ok {
		scan(v, each)
		return
	}
	if p, ok := m["path"].(string); ok && p != "" {
		visit(p)
	}
	if actions, ok := m["actions"].([]any); ok {
		for _, sub := range actions {
			scanActionMap(sub, each, visit, scan)
		}
	}
	for k, val := range m {
		if k == "path" || k == "actions" {
			continue
		}
		scan(val, each)
	}
}
