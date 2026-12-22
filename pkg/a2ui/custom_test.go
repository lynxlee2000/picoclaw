package a2ui

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCustomCatalogExamples(t *testing.T) {
	var doc struct {
		Components map[string]struct {
			Examples    []Component
			Description string
		}
	}
	if err := json.Unmarshal(CatalogSchema(CustomCatalog), &doc); err != nil {
		t.Fatal(err)
	}
	// Replace a real field in each example with invalid input. Exercise the
	// checkpoint path, including resource policies and the common envelope.
	bad := map[string]string{
		"Chart":       `{"series":[{"data":["oops"]}]}`,
		"Sparkline":   `{"data":"1,2"}`,
		"Gauge":       `{"thresholds":[{"tone":"red"}]}`,
		"Meter":       `{"min":false}`,
		"Progress":    `{"value":"50%"}`,
		"Table":       `{"columns":[{"label":"No key"}]}`,
		"Comparison":  `{"rows":[{"label":"Missing values"}]}`,
		"Timeline":    `{"items":[{"time":"10:00"}]}`,
		"KeyValue":    `{"items":[{"label":"Missing value"}]}`,
		"MediaList":   `{"items":[{"title":"Song","action":true}]}`,
		"Tree":        `{"items":[{"id":"root","label":"Root","children":[{}]}]}`,
		"Breadcrumbs": `{"items":[42]}`,
		"Metric":      `{"sparkline":[true]}`,
		"Badge":       `{"text":42}`,
		"Callout":     `{"tone":true}`,
		"Hero":        `{"subtitle":false}`,
		"Code":        `{"source":"wrong"}`,
		"Diff":        `{"mode":"unknown"}`,
		"Grid":        `{"cols":0}`,
		"Overlay":     `{"scrim":"rainbow"}`,
		"ScrollRow":   `{"arrows":1}`,
		"Split":       `{"children":["child"]}`,
		"Accordion":   `{"items":[{}]}`,
		"Collapsible": `{"open":"yes"}`,
		"Popover":     `{"trigger":true}`,
		"Mermaid":     `{"source":[]}`,
		"SVG":         `{"source":{}}`,
		"Html":        `{"source":false}`,
		"Graphic":     `{"elements":[{"type":"rect","width":2,"height":4}]}`,
		"RangeSlider": `{"value":[10]}`,
		"Combobox":    `{"options":[{"label":"Missing value"}]}`,
		"TokenField":  `{"value":[42]}`,
		"Calendar":    `{"minDate":"2026-02-30"}`,
		"NumberInput": `{"precision":-1}`,
		"Rating":      `{"max":11}`,
		"ColorPicker": `{"value":"blue"}`,
		"ToggleGroup": `{"multiple":"false"}`,
		"Switch":      `{"value":"on"}`,
		"Stepper":     `{"step":0}`,
	}
	if len(doc.Components) != 39 || len(bad) != len(doc.Components) {
		t.Fatal("catalog coverage changed")
	}
	for name, entry := range doc.Components {
		t.Run(name, func(t *testing.T) {
			if len(entry.Examples) == 0 || entry.Description == "" {
				t.Fatal("missing documentation")
			}
			for _, c := range entry.Examples {
				if c["component"] != name {
					t.Fatal("wrong example")
				}
				c["id"] = "root"
				c["@catalogId"] = CustomCatalog
				components := []Component{c}
				for _, id := range []string{"child", "second"} {
					components = append(components, Component{"id": id, "component": "Text", "text": "ok"})
				}
				validate := func() error {
					raw, err := json.Marshal(Component{"version": "1.0", "createSurface": Component{"surfaceId": "demo", "components": components}})
					if err != nil {
						t.Fatal(err)
					}
					_, err = (State{}).Apply([]Message{raw}, "", nil)
					return err
				}
				if err := validate(); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(bad[name]), &c); err != nil {
					t.Fatal(err)
				}
				if err := validate(); err == nil || !strings.Contains(err.Error(), name) {
					t.Fatalf("expected component error, got %v", err)
				}
			}
		})
	}
}

func TestCustomCatalogVersioning(t *testing.T) {
	v, err := schemas()
	if err != nil {
		t.Fatal(err)
	}
	old := Component{"component": "Grid", "id": "root", "children": []any{"child"}, "trigger": "unused"}
	if err := v.components[LegacyCustomCatalog+"#Grid"].Validate(old); err != nil {
		t.Fatal(err)
	}
	if v.components[CustomCatalog+"#Grid"].Validate(old) == nil {
		t.Fatal("accepted unrelated Popover field")
	}
}

func TestCustomBoundFieldUpdates(t *testing.T) {
	create := msg(`{"version":"1.0","createSurface":{"surfaceId":"demo","components":[{"id":"root","component":"Graphic","@catalogId":"` + CustomCatalog + `","viewBox":"0 0 20 20","elements":{"@path":"/shapes"}}],"dataModel":{"shapes":[{"tag":"circle","r":3}]}}}`)
	initial, err := (State{}).Apply([]Message{create}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	update := msg(`{"version":"1.0","updateDataModel":{"surfaceId":"demo","path":"/shapes","value":[{"tag":"circle"}]}}`)
	next, err := initial.Apply([]Message{update}, "", nil)
	if err == nil || !strings.Contains(err.Error(), "/shapes") || next.Surfaces[0].Revision != initial.Surfaces[0].Revision {
		t.Fatal("invalid bound shape should roll back", err)
	}
}

func TestCustomMissingFields(t *testing.T) {
	v, err := schemas()
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		`{"component":"Code","source":"print(1)"}`,
		`{"component":"Graphic","elements":[{"tag":"rect","width":10,"height":5}]}`,
		`{"component":"Graphic","viewBox":"0 0 20 10","elements":[{"tag":"g","children":[{"type":"rect"}]}]}`,
		`{"component":"Code","code":"literal","editable":true}`,
		`{"component":"Diff","before":"alone"}`,
		`{"component":"RangeSlider","minPath":"/low"}`,
		`{"component":"Chart","kind":"bar"}`,
	} {
		c := Component{"id": "root"}
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatal(err)
		}
		if v.components[CustomCatalog+"#"+str(c["component"])].Validate(c) == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
