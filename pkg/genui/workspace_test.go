package genui

import (
	"encoding/json"
	"strconv"
	"testing"
)

func TestWorkspaceValidShapes(t *testing.T) {
	for _, name := range []string{"Split", "Tree", "Accordion", "Breadcrumbs", "Popover"} {
		if catalog[name].Pack != PackWorkspace {
			t.Error(name)
		}
	}
	for _, src := range []string{
		`{"type":"MediaList","props":{"items":[]}}`,
		`{"type":"MediaList","props":{"path":"/selected"}}`,
		`{"type":"MediaList","props":{"itemKey":"id"}}`,
		`{"type":"Table","props":{"columns":["x",{"key":"y","type":"badge"},{"field":"z","type":"progress"}],"rows":[],"sortable":true,"searchable":true}}`,
		`{"type":"Table","props":{"columns":["x"],"rows":[],"path":"/selected"}}`,
		`{"type":"Table","props":{"columns":["x"],"rows":[],"rowKey":"name"}}`,
		`{"type":"Table","props":{"columns":["x"],"rows":[],"compact":false}}`,
		`{"type":"Table","props":{"columns":{"@":"/cols"},"rows":[]}}`,
		`{"type":"Table","props":{"columns":[{"key":"x","width":105}],"rows":[]}}`,
	} {
		c := CardDoc{Data: map[string]any{"cols": []any{map[string]any{"type": "percent"}}}}
		if err := json.Unmarshal([]byte(src), &c.Root); err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err != nil {
			t.Error(src, err)
		}
	}
}

func TestWorkspaceValidation(t *testing.T) {
	for _, raw := range []string{
		`{"type":"Split"}`,
		`{"type":"Split","props":{"ratio":0.86},"children":[{"type":"Divider"},{"type":"Divider"}]}`,
		`{"type":"Split","props":{"minA":-1},"children":[{"type":"Divider"},{"type":"Divider"}]}`,
		`{"type":"Tree","props":{"items":[{"id":"a","label":" "}]}}`,
		`{"type":"Tree","props":{"items":[{"id":"a","label":"A","children":[{"label":"B"}]}]}}`,
		`{"type":"Tree","props":{"items":[{"id":"a","label":"A","children":[{"id":"a","label":"B"}]}]}}`,
		`{"type":"Tree","props":{"items":[{"id":"a","label":"A","open":1}]}}`,
		`{"type":"Accordion","props":{"items":[{"title":"First"}]}}`,
		`{"type":"Accordion","props":{"items":[{"title":"First"}]},"children":[{"type":"Divider"},{"type":"Divider"}]}`,
		`{"type":"Popover","props":{"trigger":" "}}`,
		`{"type":"Breadcrumbs","props":{"items":["Home",{}]}}`,
		`{"type":"MediaList","props":{"path":"bad"}}`,
		`{"type":"Table","props":{"columns":[{"type":"unknown"}],"rows":[]}}`,
		`{"type":"Table","props":{"columns":[{"precision":1.5}],"rows":[]}}`,
		`{"type":"Table","props":{"columns":[{"precision":99}],"rows":[]}}`,
		`{"type":"Table","props":{"columns":[{"align":"left"}],"rows":[]}}`,
		`{"type":"Table","props":{"columns":[{"tone":"bad"}],"rows":[]}}`,
		`{"type":"Table","props":{"columns":[{"width":0}],"rows":[]}}`,
	} {
		var c CardDoc
		if err := json.Unmarshal([]byte(raw), &c.Root); err != nil {
			t.Fatal(err)
		}
		if c.Validate() == nil {
			t.Error("accepted", raw)
		}
	}
	for _, depth := range []bool{false, true} {
		var items []any
		for i := 0; i <= MaxCardNodes; i++ {
			m := map[string]any{"id": strconv.Itoa(i), "label": "Entry"}
			if depth {
				if i > MaxCardDepth/2 {
					break
				}
				if i > 0 {
					m["children"] = items
				}
				items = nil
			}
			items = append(items, m)
		}
		c := CardDoc{Data: map[string]any{"items": items}, Root: Node{Type: "Tree", Props: map[string]any{"items": map[string]any{"@": "/items"}}}}
		if c.Validate() == nil {
			t.Error("accepted unbounded data tree", depth)
		}
	}
}
