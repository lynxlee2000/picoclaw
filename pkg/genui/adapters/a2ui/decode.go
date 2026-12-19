package a2ui

import (
	"strings"

	"github.com/sipeed/picoclaw/pkg/genui"
)

func DecodeToOps(raw []byte) ([]genui.Op, error) {
	if len(raw) > genui.MaxBatchBytes {
		return nil, invalid
	}
	a, e := messages(raw)
	if e != nil {
		return nil, e
	}
	roots := map[string]string{}
	var ops []genui.Op
	positions := map[string]int{}
	if len(a) > genui.MaxItems*3 {
		return nil, invalid
	}
	for _, m := range a {
		if version, ok := m["version"]; ok && version != "v1.0" && version != "1.0" {
			return nil, invalid
		}
		var k string
		var v object
		for _, key := range []string{"createSurface", "updateComponents", "updateDataModel", "deleteSurface"} {
			if x, ok := m[key]; ok {
				if k != "" {
					return nil, invalid
				}
				k = key
				v = obj(x)
			}
		}
		id := str(v["surfaceId"])
		if strings.TrimSpace(id) == "" || len(id) > 256 {
			return nil, invalid
		}
		op := genui.Op{ID: id}
		pos, seen := positions[id]
		switch k {
		case "createSurface":
			if root, ok := v["root"]; ok && strings.TrimSpace(str(root)) == "" {
				return nil, invalid
			}
			roots[id] = str(v["root"])
			continue
		case "updateComponents":
			root := roots[id]
			if root == "" {
				root = "root"
			}
			n, e := tree(root, list(v["components"]))
			if e != nil {
				return nil, e
			}
			op.Kind = genui.OpUpsertCard
			op.Card = &genui.CardDoc{Root: n}
		case "updateDataModel":
			path := str(v["path"])
			value, ok := v["value"]
			if !ok {
				return nil, invalid
			}
			op.Kind = genui.OpPatchCard
			if path == "" || path == "/" {
				data := obj(value)
				if data == nil {
					return nil, invalid
				}
				if seen && ops[pos].Card != nil {
					card := ops[pos].Card
					card.Data = data
					if e := card.Validate(); e != nil {
						return nil, e
					}
					continue
				}
				for key, val := range data {
					op.Patches = append(op.Patches, genui.Patch{Path: "/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(key), Value: val})
				}
			} else {
				op.Patches = []genui.Patch{{Path: path, Value: value}}
			}
		case "deleteSurface":
			delete(roots, id)
			delete(positions, id)
			op.Kind = genui.OpDelete
		default:
			return nil, invalid
		}
		if e := op.Validate(); e != nil {
			return nil, e
		}
		if seen && op.Kind != genui.OpDelete {
			if err := mergeSurface(&ops[pos], op); err != nil {
				return nil, err
			}
			continue
		}
		if op.Kind != genui.OpDelete {
			positions[id] = len(ops)
		}
		ops = append(ops, op)
	}
	return ops, nil
}

// Snapshot.Apply accepts one operation per item. Collect model patches in
// message order, whether the component tree arrives before or after them.
func mergeSurface(dst *genui.Op, next genui.Op) error {
	if next.Card != nil {
		if dst.Card != nil {
			next.Card.Data = dst.Card.Data
		}
		dst.Kind, dst.Card = next.Kind, next.Card
	} else {
		dst.Patches = append(dst.Patches, next.Patches...)
	}
	if dst.Card != nil {
		editor := genui.NewDataEditor(dst.Card)
		for _, patch := range dst.Patches {
			if err := editor.SetData(patch.Path, patch.Value); err != nil {
				return err
			}
		}
		dst.Patches = nil
	}
	return dst.Validate()
}

func tree(root string, components []any) (genui.Node, error) {
	var zero genui.Node
	if len(components) > genui.MaxCardNodes {
		return zero, invalid
	}
	nodes := map[string]object{}
	for _, x := range components {
		c := obj(x)
		id := str(c["id"])
		if strings.TrimSpace(id) == "" || nodes[id] != nil {
			return zero, invalid
		}
		nodes[id] = c
	}
	var walk func(string, int, bool) (genui.Node, error)
	walk = func(id string, d int, item bool) (genui.Node, error) {
		c := nodes[id]
		if c == nil || d > genui.MaxCardDepth {
			return zero, invalid
		}
		delete(nodes, id) // A second visit is a cycle or a duplicate parent.
		typ := str(c["component"])
		if nested := obj(c["component"]); len(nested) == 1 {
			for k, v := range nested {
				typ = k
				c = obj(v)
			}
		}
		p := object{}
		n := genui.Node{ID: id, Type: typ, Props: p}
		n.Weight, _ = c["weight"].(float64)
		if x, exists := c["children"]; exists && (list(x) == nil && obj(x) == nil || c["child"] != nil) {
			return zero, invalid
		}
		children := list(c["children"])
		ch := obj(c["children"])
		if ch != nil {
			children = list(ch["explicitList"])
		}
		if child, ok := c["child"]; ok {
			children = []any{child}
		}
		for _, key := range strings.Fields("text url label options min max step placeholder multiple path trigger title labels fit alt") {
			if val, ok := c[key]; ok {
				p[key] = binding(val, item)
			}
		}
		switch typ {
		case "Row", "Column", "Card", "List":
			n.Type = "Stack"
			p["dir"] = "col"
			if typ == "Row" {
				p["dir"] = "row"
			}
			if typ == "Card" {
				p["surface"] = "outlined"
			}
			if v := c["alignment"]; v != nil {
				p["align"] = v
			}
			if v := c["distribution"]; v != nil {
				p["justify"] = v
			}
			if typ == "List" {
				t := obj(c["template"])
				if t == nil {
					t = obj(ch["template"])
				}
				if t == nil {
					t = ch
				}
				n.Each = str(t["dataBinding"])
				if n.Each == "" {
					n.Each = str(t["path"])
				}
				if n.Each == "" {
					return zero, invalid
				}
				child := str(t["componentId"])
				if child == "" {
					child = str(t["component"])
				}
				children = []any{child}
				item = true
			}
		case "Text":
			if r := map[string]string{"h1": "display", "h2": "title", "h3": "heading", "h4": "heading", "h5": "heading", "body": "body", "caption": "caption"}[str(c["usageHint"])]; r != "" {
				p["role"] = r
			}
		case "Icon":
			n.Type = "Badge"
			p["text"] = binding(c["name"], item)
		case "Tabs":
			tabs := list(c["tabs"])
			if tabs == nil {
				tabs = list(c["tabItems"])
			}
			if tabs != nil {
				var labels []any
				for _, tab := range tabs {
					t := obj(tab)
					labels = append(labels, binding(t["title"], item))
					children = append(children, t["child"])
				}
				p["labels"] = labels
			}
		case "Modal":
			if trigger := str(c["entryPointChild"]); trigger != "" {
				label, e := walk(trigger, d+1, item)
				if e != nil || (label.Type != "Text" && label.Type != "Button") || label.Props["text"] == nil {
					return zero, invalid
				}
				p["trigger"] = label.Props["text"]
			}
			if c["contentChild"] != nil {
				children = []any{c["contentChild"]}
			}
		case "Button":
			if p["label"] != nil {
				p["text"] = p["label"]
				delete(p, "label")
			}
		case "TextField", "CheckBox", "MultipleChoice", "Slider", "DateTimeInput":
			if typ == "MultipleChoice" {
				n.Type = "Choice"
			}
			if typ == "DateTimeInput" {
				n.Type = "DateTime"
			}
			for _, key := range []string{"value", "text", "selections", "selectedValues"} {
				if path := str(obj(c[key])["path"]); path != "" {
					p["path"] = path
				}
			}
			delete(p, "text")
			if typ == "DateTimeInput" {
				date, _ := c["enableDate"].(bool)
				clock, _ := c["enableTime"].(bool)
				if date && clock {
					p["kind"] = "datetime"
				} else if date {
					p["kind"] = "date"
				} else if clock {
					p["kind"] = "time"
				}
			}
			if c["minValue"] != nil {
				p["min"] = c["minValue"]
			}
			if c["maxValue"] != nil {
				p["max"] = c["maxValue"]
			}
		case "Image", "Divider":
		default:
			return zero, invalid
		}
		if a := obj(c["action"]); a != nil {
			if event := obj(a["event"]); event != nil {
				a = event
			}
			payload := obj(a["context"])
			for key, val := range payload {
				payload[key] = binding(val, item)
			}
			if entries := list(a["context"]); entries != nil {
				payload = object{}
				for _, x := range entries {
					entry := obj(x)
					payload[str(entry["key"])] = binding(entry["value"], item)
				}
			}
			n.Action = &genui.Action{Type: "submit", Event: str(a["name"]), Payload: payload}
		}
		for _, ref := range children {
			child, e := walk(str(ref), d+1, item)
			if e != nil {
				return zero, e
			}
			if typ == "Button" && child.Type == "Text" && len(children) == 1 {
				p["text"] = child.Props["text"]
			} else {
				n.Children = append(n.Children, child)
			}
		}
		return n, nil
	}
	n, e := walk(root, 1, false)
	if e != nil || len(nodes) > 0 {
		return zero, invalid
	}
	return n, nil
}
func binding(v any, item bool) any {
	m := obj(v)
	if path := str(m["path"]); path != "" {
		if item && !strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "@") {
			path = "@item/" + strings.TrimPrefix(path, "./")
		}
		return object{"@": path}
	}
	for _, k := range []string{"literalString", "literalNumber", "literalBoolean"} {
		if x, ok := m[k]; ok {
			return x
		}
	}
	return v
}
