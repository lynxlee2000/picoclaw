package genui

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestChartValidShapes(t *testing.T) {
	for _, c := range components {
		if !one(c.Pack, "core genui-charts genui-workspace genui-forms") {
			t.Fatal(c)
		}
	}
	for _, src := range []string{
		`{"kind":"line","series":[{"name":"Trend","data":[1,2]}]}`,
		`{"kind":"line","data":[{"label":"A","value":1}],"referenceLine":2}`,
		`{"kind":"bar","series":[[1,2],{"values":[2,4],"accent":"blue"}],"stacked":true,"referenceLine":{"value":5,"label":"Goal"}}`,
		`{"kind":"scatter","data":[1,3]}`,
		`{"kind":"range","data":[[0,1],{"low":1,"high":3}]}`,
		`{"kind":"line","series":[{"type":"range","low":[1],"high":[2]}]}`,
		`{"kind":"line","series":[{"axis":"right","data":[1]}]}`,
		`{"kind":"line","series":{"@":"/series"}}`,
		`{"kind":"area","data":[4],"autoExtrema":false}`,
		`{"kind":"line","data":{"$":"slice(/items,0)"}}`,
		`{"kind":"line","data":[4],"yAxis":{"min":{"$":"minOf(/items)"},"max":10}}`,
	} {
		var p map[string]any
		if err := json.Unmarshal([]byte(src), &p); err != nil {
			t.Fatal(err)
		}
		c := CardDoc{Data: map[string]any{"series": []any{map[string]any{"curve": "step", "data": []any{2}}}}, Root: Node{Type: "Stack", Children: []Node{{Type: "Chart", Props: p}}}}
		if err := c.Validate(); err != nil {
			t.Error(src, err)
		}
	}
}

func TestChartInvalidFields(t *testing.T) {
	for _, src := range []string{
		`"kind":"other"`, `"kind":"scatter","data":["x"]`, `"series":[{"type":"bar","data":[null]}]`, `"yAxis":42`, `"yAxis":{"min":1,"max":1}`, `"yAxis":{"scale":"other"}`, `"yAxis":{"format":"other"}`, `"yAxisRight":{"unit":2}`, `"yAxis":{"zeroBaseline":"yes"}`, `"xAxis":{"ticks":1.2}`, `"xAxis":{"ticks":0}`, `"xAxis":{"label":2}`, `"curve":"bad"`, `"stackMode":"bad"`, `"autoExtrema":1`, `"path":"bad"`,
		`"series":[{"type":"dots","data":[1]}]`, `"series":[{"axis":"top","values":[1]}]`, `"series":[{"type":"range","low":[1]}]`, `"series":[{"type":"range","low":[1],"high":[]}]`, `"series":[{"type":"range","data":[[2,1]]}]`, `"series":[{"type":"range","data":[{"high":1}]}]`, `"series":[{"curve":"bad","values":[1]}]`,
		`"referenceLines":[{"value":"x"}]`, `"referenceLines":[{"tone":"bad","value":2}]`, `"bands":[{"axis":"bad","from":1,"to":2}]`, `"bands":[{"from":2,"to":1}]`, `"bands":[{"from":1,"to":2,"other":1}]`, `"annotations":[{"index":-1,"label":"bad"}]`, `"annotations":[{"index":1}]`, `"annotations":[{"index":0,"label":""}]`,
	} {
		p := map[string]any{"kind": "line", "data": []any{1}}
		if err := json.Unmarshal([]byte("{"+src+"}"), &p); err != nil {
			t.Fatal(err)
		}
		c := CardDoc{Root: Node{Type: "Chart", Props: p}}
		if err := c.Validate(); err == nil || strings.TrimSpace(err.Error()) == "" {
			t.Error(src)
		}
	}
}
