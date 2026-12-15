package a2ui

import (
	"fmt"
	"slices"
)

// ChartSeries represents a named numeric series for the Chart component.
type ChartSeries struct {
	Name   any
	Values any
	Color  string
}

// ParseChartSeries parses Chart.series from a component property.
func ParseChartSeries(raw any) []ChartSeries {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]ChartSeries, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		colorStr, _ := m["color"].(string)
		out = append(out, ChartSeries{
			Name:   m["name"],
			Values: m["values"],
			Color:  colorStr,
		})
	}
	return out
}

// TableColumnSpec defines a column in the Table component.
type TableColumnSpec struct {
	ID       string
	Title    any
	Align    string
	Sortable bool
}

// ParseTableColumns parses Table.columns (accepts either column objects or string titles).
func ParseTableColumns(raw any) []TableColumnSpec {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]TableColumnSpec, 0, len(items))
	for _, item := range items {
		switch x := item.(type) {
		case string:
			if x != "" {
				out = append(out, TableColumnSpec{ID: x, Title: x, Sortable: true})
			}
		case map[string]any:
			id, _ := x["id"].(string)
			title := x["title"]
			if id == "" {
				if ts, ok := title.(string); ok {
					id = ts
				}
			}
			if title == nil {
				title = id
			}
			if id == "" {
				continue
			}
			align, _ := x["align"].(string)
			sortable := true
			if s, ok := x["sortable"].(bool); ok {
				sortable = s
			}
			out = append(out, TableColumnSpec{
				ID:       id,
				Title:    title,
				Align:    align,
				Sortable: sortable,
			})
		}
	}
	return out
}

// ResolveNumberList preserves point positions. An invalid entry invalidates
// the series rather than shifting the following values to different labels.
func (s *Surface) ResolveNumberList(raw any, scope string) []float64 {
	values, _ := chartNumbers(s.ResolveValue(raw, scope))
	return values
}

func chartNumbers(raw any) ([]float64, error) {
	switch items := raw.(type) {
	case []float64:
		return slices.Clone(items), nil
	case []any:
		values := make([]float64, len(items))
		for i, item := range items {
			n, valid := sceneNumber(item)
			if !valid {
				return nil, fmt.Errorf("chart values[%d] must be a finite number", i)
			}
			values[i] = n
		}
		return values, nil
	default:
		return nil, fmt.Errorf("chart values must be an array of numbers")
	}
}
