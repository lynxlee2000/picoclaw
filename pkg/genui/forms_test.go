package genui

import (
	"encoding/json"
	"testing"
)

func TestFormValidShapes(t *testing.T) {
	for _, name := range []string{"RangeSlider", "Combobox", "TokenField", "Calendar", "NumberInput", "Rating", "ColorPicker", "ToggleGroup"} {
		if catalog[name].Pack != PackForms {
			t.Error(name)
		}
	}
	for _, src := range []string{
		`{"type":"Code","props":{"code":""}}`,
		`{"type":"Diff","props":{"before":"a","after":"b"}}`,
		`{"type":"Diff","props":{"diff":"-a"}}`,
		`{"type":"Code","props":{"code":"a","editable":false}}`,
		`{"type":"Code","props":{"editable":true,"path":"/v"}}`,
		`{"type":"Diff","props":{"before":"a","editable":true,"path":"/v"}}`,
		`{"type":"Diff","props":{"diff":"-a","path":"/v"}}`,
		`{"type":"RangeSlider","props":{"minPath":"/lo","maxPath":"/hi"}}`,
		`{"type":"Rating","props":{"path":"/v","max":10}}`,
		`{"type":"Calendar","props":{"path":"/day","minDate":"2024-02-29","maxDate":"2024-02-29"}}`,
		`{"type":"NumberInput","props":{"path":"/v","precision":12,"decimal":true}}`,
		`{"type":"ToggleGroup","props":{"path":"/v","options":["A",{"label":"Other","value":false,"icon":"file"}]}}`,
	} {
		var c CardDoc
		if err := json.Unmarshal([]byte(src), &c.Root); err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err != nil {
			t.Error(src, err)
		}
	}
}

func TestFormValidation(t *testing.T) {
	for _, raw := range []string{
		`{"type":"RangeSlider"}`,
		`{"type":"RangeSlider","props":{"path":"/invalid"}}`,
		`{"type":"RangeSlider","props":{"path":"/reversed"}}`,
		`{"type":"TokenField","props":{"path":"/invalid"}}`,
		`{"type":"RangeSlider","props":{"minPath":"/lo"}}`,
		`{"type":"RangeSlider","props":{"minPath":"bad","maxPath":"/hi"}}`,
		`{"type":"RangeSlider","props":{"minPath":"/lo","maxPath":"/lo"}}`,
		`{"type":"RangeSlider","props":{"path":"/v","minPath":"/lo","maxPath":"/hi"}}`,
		`{"type":"RangeSlider","props":{"path":"/v","min":9,"max":2}}`,
		`{"type":"Combobox","props":{"path":"/v","options":[{"label":"A"}]}}`,
		`{"type":"Combobox","props":{"path":"/v","options":[{"label":"A","value":1,"icon":"file"}]}}`,
		`{"type":"Combobox","props":{"path":"/v","options":{"@":"/invalid"}}}`,
		`{"type":"TokenField","props":{"path":"/v","suggestions":[1]}}`,
		`{"type":"Calendar","props":{"path":"/v","minDate":"2025-02-29"}}`,
		`{"type":"Calendar","props":{"path":"/v","maxDate":"2025-2-01"}}`,
		`{"type":"Calendar","props":{"path":"/v","minDate":"2025-01-02","maxDate":"2025-01-01"}}`,
		`{"type":"NumberInput","props":{"path":"/v","precision":1.5}}`,
		`{"type":"NumberInput","props":{"path":"/v","precision":13}}`,
		`{"type":"NumberInput","props":{"path":"/v","step":0}}`,
		`{"type":"Rating"}`,
		`{"type":"Rating","props":{"value":2,"path":"/v"}}`,
		`{"type":"Rating","props":{"value":6}}`,
		`{"type":"Rating","props":{"value":2,"max":11}}`,
		`{"type":"Rating","props":{"path":"/v","max":0}}`,
		`{"type":"ColorPicker","props":{"path":"/v","inline":"yes"}}`,
		`{"type":"ToggleGroup","props":{"path":"/v","options":[{"label":"A","value":[],"icon":"file"}]}}`,
		`{"type":"ToggleGroup","props":{"path":"/v","options":[{"label":"A","value":"a","icon":2}]}}`,
		`{"type":"Code","props":{"path":"/v"}}`,
		`{"type":"Code","props":{"editable":true,"code":"x"}}`,
		`{"type":"Diff","props":{"before":"a","after":"b","editable":true}}`,
		`{"type":"Diff","props":{"before":"a","editable":false,"path":"/v"}}`,
	} {
		c := CardDoc{Data: map[string]any{"invalid": []any{false}, "reversed": map[string]any{"min": 4, "max": 1}}}
		if err := json.Unmarshal([]byte(raw), &c.Root); err != nil {
			t.Fatal(err)
		}
		if c.Validate() == nil {
			t.Error("accepted", raw)
		}
	}
}
