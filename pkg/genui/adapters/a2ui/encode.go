package a2ui

import (
	"fmt"
	"strings"

	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/genui/expr"
)

func encodeValue(x any) any {
	switch v := x.(type) {
	case object:
		if path := str(v["@"]); path != "" {
			return object{"path": strings.TrimPrefix(path, "@item/")}
		}
		out := object{}
		for k, y := range v {
			out[k] = encodeValue(y)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, y := range v {
			out[i] = encodeValue(y)
		}
		return out
	}
	return x
}

func EncodeFromCard(id string, c *genui.CardDoc) ([]Message, error) {
	return encodeCard(id, c, "")
}

func fallbackText(n genui.Node, data object) string {
	var parts []string
	for _, field := range []string{"title", "subtitle", "text", "label", "value", "unit"} {
		value, err := expr.Resolve(n.Props[field], data)
		if err != nil || value == nil || obj(value) != nil || list(value) != nil {
			continue
		}
		parts = append(parts, fmt.Sprint(value))
	}
	if len(parts) == 0 {
		return n.Type
	}
	return strings.Join(parts, " · ")
}

func encodeCard(id string, c *genui.CardDoc, identity string) ([]Message, error) {
	if c == nil || id == "" {
		return nil, invalid
	}
	if e := c.Validate(); e != nil {
		return nil, e
	}
	used := map[string]bool{}
	var reserve func(genui.Node)
	reserve = func(n genui.Node) {
		used[n.ID] = true
		for _, ch := range n.Children {
			reserve(ch)
		}
	}
	reserve(c.Root)
	var components []object
	counter := 0
	var flatten func(genui.Node) string
	flatten = func(n genui.Node) string {
		key := n.ID
		if key == "" {
			if len(components) == 0 && !used["root"] {
				key = "root"
			} else {
				for key == "" || used[key] {
					counter++
					key = fmt.Sprintf("node%d", counter)
				}
			}
			used[key] = true
		}
		v := object{"id": key, "component": n.Type}
		components = append(components, v)
		for k, x := range n.Props {
			v[k] = encodeValue(x)
		}
		if n.Weight != 0 {
			v["weight"] = n.Weight
		}
		if n.Each != "" && (n.Type != "Stack" || len(n.Children) != 1) {
			clear(v)
			v["id"] = key
			inner := n
			inner.ID = ""
			inner.Each = ""
			v["component"] = "List"
			v["template"] = object{"componentId": flatten(inner), "dataBinding": n.Each}
			return key
		}
		var refs []string
		for _, ch := range n.Children {
			refs = append(refs, flatten(ch))
		}
		if len(refs) > 0 {
			v["children"] = refs
		}
		switch n.Type {
		case "Stack":
			v["component"] = "Column"
			if v["dir"] == "row" {
				v["component"] = "Row"
			} else if v["surface"] != nil {
				v["component"] = "Card"
			}
			for k, to := range map[string]string{"align": "alignment", "justify": "distribution"} {
				if v[k] != nil {
					v[to] = v[k]
					delete(v, k)
				}
			}
			delete(v, "dir")
			delete(v, "surface")
			if n.Each != "" && len(refs) == 1 {
				v["component"] = "List"
				v["template"] = object{"componentId": refs[0], "dataBinding": n.Each}
				delete(v, "children")
			}
		case "Text":
			if role := str(v["role"]); role != "" {
				v["usageHint"] = map[string]string{"display": "h1", "title": "h2", "heading": "h3", "caption": "caption", "body": "body"}[role]
				delete(v, "role")
			}
		case "Choice":
			v["component"] = "MultipleChoice"
		case "DateTime":
			v["component"] = "DateTimeInput"
		case "Badge":
			v["component"] = "Icon"
			v["name"] = v["text"]
			delete(v, "text")
		case "Button":
			if n.Action == nil || n.Action.Type != "submit" {
				v["component"] = "Text"
			}
		case "Image", "Divider", "Tabs", "Modal", "TextField", "CheckBox", "Slider":
		default:
			clear(v)
			v["id"] = key
			if len(refs) > 0 {
				v["component"] = "Column"
				v["children"] = refs
			} else {
				v["component"] = "Text"
				v["text"] = fallbackText(n, c.Data)
			}
		}
		if path := str(v["path"]); path != "" {
			field := map[string]string{"TextField": "text", "Slider": "value", "CheckBox": "value", "DateTime": "value", "Choice": "selections"}[n.Type]
			if field != "" {
				v[field] = object{"path": path}
				delete(v, "path")
			}
		}
		if a := n.Action; a != nil && a.Type == "submit" {
			context := object{}
			for k, val := range a.Payload {
				context[k] = encodeValue(val)
			}
			if identity != "" {
				context[identityKey] = identity
			}
			v["action"] = object{"name": a.Event, "context": context}
		}
		return key
	}
	root := flatten(c.Root)
	data := c.Data
	if data == nil {
		data = object{}
	}
	return []Message{message("createSurface", object{"surfaceId": id, "root": root, "catalogId": "https://a2ui.org/specification/v1_0/basic_catalog.json"}), message("updateComponents", object{"surfaceId": id, "components": components}), message("updateDataModel", object{"surfaceId": id, "path": "/", "value": data})}, nil
}
func EncodeFromItem(i genui.Item) ([]Message, error) {
	c := i.Card
	if c == nil && i.Canvas != nil {
		s := i.Canvas.Summary
		if s == "" {
			s = i.Fallback
		}
		if s == "" {
			s = i.Title
		}
		c = &genui.CardDoc{Root: genui.Node{Type: "Text", Props: object{"text": "[Canvas] " + s}}}
	}
	identity := ""
	if i.InstanceID != "" && i.Revision != 0 {
		identity = fmt.Sprintf("%d:%s", i.Revision, i.InstanceID)
	}
	a, e := encodeCard(i.ID, c, identity)
	if e == nil {
		v := obj(a[0]["createSurface"])
		v["instanceId"] = i.InstanceID
		v["revision"] = i.Revision
	}
	return a, e
}

func DeleteSurface(id string) Message { return message("deleteSurface", object{"surfaceId": id}) }
