package genui

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/genui/expr"
)

const maxValueDepth = 96

func one(s, list string) bool { return slices.Contains(strings.Fields(list), s) }

type DataEditor struct{ card *CardDoc }

func NewDataEditor(c *CardDoc) *DataEditor { return &DataEditor{c} }

func GetPointer(v any, p string) (any, bool) { return expr.Get(v, p) }

func (e *DataEditor) SetData(path string, value any) error {
	a, err := expr.Tokens(path)
	if err != nil {
		return err
	}
	v, err := expr.Set(e.card.Data, a, value)
	if err != nil {
		return err
	}
	data, ok := v.(map[string]any)
	if !ok {
		return expr.ErrPath
	}
	b, err := json.Marshal(data)
	if err != nil || len(b) > MaxCardDataBytes {
		return errors.New("card data too large")
	}
	e.card.Data = data
	return nil
}

func (c CardDoc) Validate() error {
	if c.Surface != "" && !slices.Contains(commonFields["surface"].Enum, c.Surface) || c.Accent != "" && !slices.Contains(commonFields["accent"].Enum, c.Accent) {
		return errors.New("invalid card theme")
	}
	b, e := json.Marshal(c.Data)
	if e != nil || len(b) > MaxCardDataBytes {
		return errors.New("invalid card data")
	}
	count := 0
	ids := map[string]bool{}
	var walk func(Node, int) error
	walk = func(n Node, d int) error {
		count++
		props, ok := catalog[n.Type]
		if !ok || d > MaxCardDepth || count > MaxCardNodes || n.Weight < 0 || ids[n.ID] || len(n.Children) > 0 && !props.AllowsChild {
			return fmt.Errorf("invalid node %q or tree limit", n.Type)
		}
		if n.ID != "" {
			ids[n.ID] = true
		}
		if _, e := expr.Tokens(n.Each); e != nil || n.Filter != nil && n.Each == "" {
			return errors.New("invalid iteration")
		}
		for _, v := range []any{n.Visible, n.Filter, n.Checks, n.Accessibility} {
			if err := bindings(v, 0); err != nil {
				return err
			}
		}
		if !booleanBinding(n.Visible) || !booleanBinding(n.Filter) {
			return errors.New("visible and filter need boolean expressions")
		}
		if n.Type == "Chart" {
			if err := validateChart(n.Props); err != nil {
				return err
			}
		}
		if n.Type == "Callout" && n.Props["title"] == nil && n.Props["text"] == nil {
			return errors.New("empty Callout")
		}
		if n.Type == "Button" && n.Action == nil {
			return errors.New("button needs action")
		}
		for _, row := range n.actionRows(c.Data) {
			if m, _ := row.(map[string]any); m["action"] != nil && RowAction(m["action"]) == nil {
				return errors.New("invalid row action")
			}
		}
		if n.Action != nil && !n.Action.valid(0) {
			return errors.New("invalid action")
		}
		for _, p := range props.Props {
			if n.Type == "Code" && p.Name == "code" && n.Props["editable"] == true {
				continue
			}
			if p.Required && n.Props[p.Name] == nil {
				return fmt.Errorf("%s requires %s", n.Type, p.Name)
			}
		}
		for k, v := range n.Props {
			field, ok := props.fields[k]
			if !ok {
				return fmt.Errorf("unknown %s property %s", n.Type, k)
			}
			if err := bindings(v, 0); err != nil {
				return err
			}
			s, _ := v.(string)
			if k == "viewBox" {
				fields := strings.Fields(s)
				if len(fields) != 4 {
					return errors.New("invalid viewBox")
				}
				for j, x := range fields {
					f, e := strconv.ParseFloat(x, 64)
					if e != nil || math.IsInf(f, 0) || math.IsNaN(f) || j >= 2 && f <= 0 {
						return errors.New("invalid viewBox")
					}
				}
			}
			if k == "elements" {
				if !graphic(v, 0) {
					return errors.New("unsafe graphic")
				}
				continue
			}
			if field.Type == "path" {
				if _, e := expr.Tokens(s); s == "" || e != nil {
					return expr.ErrPath
				}
			}
			if m, ok := v.(map[string]any); ok && (m["@"] != nil || m["$"] != nil) {
				continue
			}
			if err := literalProperty(n.Type, k, v); err != nil {
				return err
			}
			if len(field.Enum) > 0 && !slices.Contains(field.Enum, s) {
				return fmt.Errorf("invalid %s", k)
			}
			if k == "cols" || k == "span" {
				if !one(fmt.Sprint(v), "1 2 3 4 5 6") {
					return errors.New("invalid grid width")
				}
			}
			if k == "url" || k == "poster" || k == "image" {
				if LinkURL(s) == "" || !strings.HasPrefix(s, "https://") && !strings.HasPrefix(s, "http://") {
					return errors.New("invalid asset URL")
				}
			}
			if k == "items" && (n.Type == "MediaList" || n.Type == "Timeline") {
				if list, ok := v.([]any); ok {
					for _, rawItem := range list {
						m, ok := rawItem.(map[string]any)
						if !ok {
							continue
						}
						if img, ok := m["image"].(string); ok && strings.TrimSpace(img) != "" {
							if LinkURL(img) == "" || !strings.HasPrefix(img, "https://") && !strings.HasPrefix(img, "http://") {
								return errors.New("invalid asset URL")
							}
						}
					}
				}
			}
			if field.Type == "array" {
				if _, ok := v.([]any); !ok {
					return fmt.Errorf("%s requires array", k)
				}
			}
		}
		if err := validateForm(n, c.Data); err != nil {
			return fmt.Errorf("%s: %w", n.Type, err)
		}
		if err := validateWorkspace(n, c.Data); err != nil {
			return err
		}
		for _, ch := range n.Children {
			if err := walk(ch, d+1); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(c.Root, 1)
}

func bindings(v any, d int) error {
	if d > MaxCardDepth {
		return errors.New("property depth exceeded")
	}
	switch x := v.(type) {
	case []any:
		for _, y := range x {
			if e := bindings(y, d+1); e != nil {
				return e
			}
		}
	case map[string]any:
		_, pointer := x["@"]
		_, expression := x["$"]
		if pointer || expression {
			if fallback, ok := x["default"]; ok {
				switch fallback.(type) {
				case map[string]any, []any:
					return errors.New("binding default must be a scalar")
				}
			}
			return expr.Check(x)
		}
		for _, y := range x {
			if e := bindings(y, d+1); e != nil {
				return e
			}
		}
	case string:
		return expr.Check(x)
	}
	return nil
}

func (a Action) valid(d int) bool {
	if d > MaxCardDepth || bindings(a.Value, 0) != nil || bindings(a.Payload, 0) != nil || expr.Check(a.UserMessage) != nil {
		return false
	}
	switch a.Type {
	case "set", "inc", "toggle", "reset":
		_, e := expr.Tokens(a.Path)
		return e == nil && (a.Path != "" || a.Type == "reset") && (a.Min == nil || a.Max == nil || *a.Min <= *a.Max)
	case "batch":
		for _, v := range a.Actions {
			if !v.valid(d + 1) {
				return false
			}
		}
		return len(a.Actions) > 0 && len(a.Actions) <= MaxCardNodes
	case "openUrl":
		return LinkURL(a.URL) != ""
	case "openStage":
		return true
	case "submit":
		b, err := json.Marshal(a.Payload)
		return err == nil && len(b) <= MaxActionPayloadBytes && strings.TrimSpace(a.Event) != ""
	}
	return false
}

func (a Action) accepts(name string) bool {
	return a.Type == "submit" && a.Event == name || a.Type == "batch" && slices.ContainsFunc(a.Actions, func(ch Action) bool { return ch.accepts(name) })
}

// RowAction decodes the same action vocabulary for comparison columns and media rows.
func RowAction(raw any) *Action {
	if raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	var a Action
	if err != nil || json.Unmarshal(b, &a) != nil || !a.valid(0) {
		return nil
	}
	return &a
}
func (n Node) actionRows(data map[string]any) []any {
	var key string
	switch n.Type {
	case "Comparison":
		key = "columns"
	case "MediaList":
		key = "items"
	default:
		return nil
	}
	value, _ := expr.Resolve(n.Props[key], data)
	rows, _ := value.([]any)
	return rows
}
func (n Node) accepts(name string, data map[string]any) bool {
	for _, row := range n.actionRows(data) {
		m, _ := row.(map[string]any)
		if a := RowAction(m["action"]); a != nil && a.accepts(name) {
			return true
		}
	}
	return n.Action != nil && n.Action.accepts(name) || slices.ContainsFunc(n.Children, func(ch Node) bool { return ch.accepts(name, data) })
}

var libraryName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

var svgValue = regexp.MustCompile(`^[a-zA-Z0-9#., %+-]+$`)

func graphic(v any, d int) bool {
	a, ok := v.([]any)
	if !ok || len(a) == 0 || d > MaxCardDepth {
		return false
	}
	for _, raw := range a {
		m, ok := raw.(map[string]any)
		if !ok || !one(fmt.Sprint(m["tag"]), "path circle rect line polygon polyline g linearGradient text") {
			return false
		}
		for k, x := range m {
			if k == "children" {
				if !graphic(x, d+1) {
					return false
				}
				continue
			}
			if !one(k, "tag id x y x1 y1 x2 y2 cx cy r rx ry width height d points fill stroke stroke-width opacity font-size text-anchor text") || !svgValue.MatchString(fmt.Sprint(x)) {
				return false
			}
		}
	}
	return true
}

func booleanBinding(v any) bool {
	switch x := v.(type) {
	case nil, bool:
		return true
	case map[string]any:
		return x["@"] != nil || x["$"] != nil
	}
	return false
}

func literalProperty(typ, k string, v any) error {
	invalid := fmt.Errorf("invalid %s.%s", typ, k)
	field := catalog[typ].fields[k]
	switch {
	case field.Type == "boolean":
		if _, ok := v.(bool); !ok {
			return invalid
		}
	case field.Type == "string":
		if _, ok := v.(string); !ok {
			return invalid
		}
	case field.Type == "number":
		switch v.(type) {
		case int, int32, int64, float32, float64, json.Number:
		default:
			return invalid
		}
		n, err := strconv.ParseFloat(fmt.Sprint(v), 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || one(k, "step minWidth width") && n <= 0 {
			return invalid
		}
	case k == "items" && typ == "Timeline":
		rows, ok := v.([]any)
		if !ok {
			return invalid
		}
		for _, row := range rows {
			item, ok := row.(map[string]any)
			if !ok || item["title"] == nil {
				return invalid
			}
			for field := range item {
				if !one(field, "time badge title subtitle detail meta image status") {
					return invalid
				}
			}
		}
	case k == "sparkline":
		points, ok := v.([]any)
		if !ok {
			return invalid
		}
		for _, point := range points {
			if err := literalProperty("Progress", "value", point); err != nil {
				return invalid
			}
		}
	}
	return nil
}

func chartBinding(v any) bool { m, _ := v.(map[string]any); return m["@"] != nil || m["$"] != nil }

func chartNumber(v any) (float64, bool) {
	switch v.(type) {
	case int, int32, int64, float32, float64, json.Number:
		n, err := strconv.ParseFloat(fmt.Sprint(v), 64)
		return n, err == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
	}
	return 0, false
}

func validateChart(p map[string]any) error {
	if p["data"] == nil && p["series"] == nil {
		return errors.New("Chart requires data or series")
	}
	if p["data"] != nil {
		if err := validateSamples(p["data"], p["kind"]); err != nil {
			return fmt.Errorf("Chart.data: %w", err)
		}
	}
	for key, fields := range chartFields {
		raw, exists := p[key]
		if !exists || chartBinding(raw) {
			continue
		}
		rows := []any{raw}
		if catalog["Chart"].fields[key].Type == "array" {
			var ok bool
			rows, ok = raw.([]any)
			if !ok {
				return fmt.Errorf("Chart.%s requires array", key)
			}
		}
		for i, row := range rows {
			if chartBinding(row) {
				continue
			}
			m, ok := row.(map[string]any)
			if !ok && key == "series" {
				if _, array := row.([]any); array {
					m = map[string]any{"data": row}
					ok = true
				}
			}
			if !ok {
				return fmt.Errorf("Chart.%s requires object", key)
			}
			if err := validateChartObject(key, m, fields, p["kind"]); err != nil {
				where := "Chart." + key
				if catalog["Chart"].fields[key].Type == "array" {
					where += fmt.Sprintf("[%d]", i)
				}
				return fmt.Errorf("%s: %w", where, err)
			}
		}
	}
	return nil
}

func validateObject(m map[string]any, fields map[string]PropSpec, allowExtra bool) error {
	for k, f := range fields {
		if f.Required && m[k] == nil {
			return fmt.Errorf("missing %s", k)
		}
	}
	for k, v := range m {
		f, ok := fields[k]
		if !ok && allowExtra {
			continue
		}
		if !ok {
			return fmt.Errorf("unknown property %s", k)
		}
		if chartBinding(v) {
			continue
		}
		if f.Type == "tone" || f.Type == "accent" {
			f = commonFields[f.Type]
		}
		switch f.Type {
		case "number", "index", "ticks":
			n, ok := chartNumber(v)
			if !ok || f.Type == "index" && (n < 0 || n != math.Trunc(n)) || f.Type == "ticks" && (n < 1 || n > 100 || n != math.Trunc(n)) {
				return fmt.Errorf("invalid %s (%s)", k, f.Type)
			}
		case "array":
			if _, ok := v.([]any); !ok {
				return fmt.Errorf("%s requires array", k)
			}
		case "boolean":
			if _, ok := v.(bool); !ok {
				return fmt.Errorf("%s requires boolean", k)
			}
		case "string":
			s, ok := v.(string)
			if !ok || len(f.Enum) > 0 && !slices.Contains(f.Enum, s) || f.Required && strings.TrimSpace(s) == "" {
				return fmt.Errorf("invalid %s", k)
			}
		}
	}
	return nil
}

func validateRangePaths(p, data map[string]any) error {
	path, _ := p["path"].(string)
	lo, _ := p["minPath"].(string)
	hi, _ := p["maxPath"].(string)
	var a, b any
	if path == "" {
		if lo == "" || hi == "" || lo == hi {
			return errors.New("use path or distinct minPath and maxPath")
		}
		a, _ = expr.Get(data, lo)
		b, _ = expr.Get(data, hi)
	} else {
		if lo != "" || hi != "" {
			return errors.New("cannot combine path with minPath or maxPath")
		}
		value, _ := expr.Get(data, path)
		switch x := value.(type) {
		case nil:
			return nil
		case map[string]any:
			a, b = x["min"], x["max"]
		case []any:
			if len(x) == 2 {
				a, b = x[0], x[1]
			}
		}
		if a == nil || b == nil {
			return errors.New("path must reference {min,max} or [low,high]")
		}
	}
	low, validLo := chartNumber(a)
	high, validHi := chartNumber(b)
	if a != nil && !validLo || b != nil && !validHi || validLo && validHi && low > high {
		return errors.New("expected ordered numeric endpoints")
	}
	return nil
}

func validateForm(n Node, data map[string]any) error {
	p := n.Props
	switch n.Type {
	case "Code", "Diff":
		editable := p["editable"] == true
		if (editable || chartBinding(p["editable"])) && p["path"] == nil {
			return errors.New("editable requires path")
		}
		if n.Type == "Diff" && p["diff"] == nil && (p["before"] == nil || p["after"] == nil && !editable) {
			return errors.New("requires diff or before and after (editable path may supply after)")
		}
	case "RangeSlider", "NumberInput":
		if n.Type == "RangeSlider" {
			if err := validateRangePaths(p, data); err != nil {
				return err
			}
		}
		lo, hasLo := chartNumber(p["min"])
		hi, hasHi := chartNumber(p["max"])
		if hasLo && hasHi && lo >= hi {
			return errors.New("min must be less than max")
		}
		if v, ok := chartNumber(p["precision"]); ok && (v < 0 || v > 12 || v != math.Trunc(v)) {
			return errors.New("precision must be an integer from 0 to 12")
		}
	case "Calendar":
		for _, k := range []string{"minDate", "maxDate"} {
			if s, ok := p[k].(string); ok {
				if _, err := time.Parse(time.DateOnly, s); err != nil {
					return fmt.Errorf("%s requires YYYY-MM-DD", k)
				}
			}
		}
		lo, _ := p["minDate"].(string)
		if hi, ok := p["maxDate"].(string); ok && lo > hi {
			return errors.New("minDate exceeds maxDate")
		}
	case "Rating":
		if (p["value"] == nil) == (p["path"] == nil) {
			return errors.New("requires either path or value")
		}
		top, ok := chartNumber(p["max"])
		if ok && (top < 1 || top > 10 || top != math.Trunc(top)) {
			return errors.New("max must be an integer from 1 to 10")
		}
		if p["max"] == nil {
			top, ok = 5, true
		}
		if v, literal := chartNumber(p["value"]); literal && (v < 0 || v != math.Trunc(v) || ok && v > top) {
			return errors.New("value must be a whole number of stars in range")
		}
	case "Combobox", "ToggleGroup", "TokenField":
		key := "options"
		if n.Type == "TokenField" {
			key = "suggestions"
			path, _ := p["path"].(string)
			if v, _ := expr.Get(data, path); v != nil {
				tokens, ok := v.([]any)
				if !ok {
					return errors.New("path must reference a string array")
				}
				for i, tok := range tokens {
					if _, ok := tok.(string); !ok {
						return fmt.Errorf("token %d must be a string", i)
					}
				}
			}
		}
		raw := p[key]
		if chartBinding(raw) {
			raw, _ = expr.Resolve(raw, data)
		}
		if raw == nil {
			return nil
		}
		items, ok := raw.([]any)
		if !ok || key == "options" && len(items) == 0 {
			return fmt.Errorf("invalid %s array", key)
		}
		for i, item := range items {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" || chartBinding(item) {
				continue
			}
			if key == "suggestions" {
				return fmt.Errorf("suggestions[%d] requires a string", i)
			}
			m, _ := item.(map[string]any)
			if err := validateObject(m, optionFields[n.Type], false); err != nil {
				return fmt.Errorf("options[%d]: %w", i, err)
			}
			if v := m["value"]; !chartBinding(v) {
				switch v.(type) {
				case []any, map[string]any:
					return fmt.Errorf("options[%d].value must be scalar", i)
				}
			}
		}
	}
	return nil
}

func validateWorkspace(n Node, data map[string]any) error {
	p := n.Props
	switch n.Type {
	case "Split":
		if len(n.Children) != 2 {
			return errors.New("Split requires exactly two children")
		}
		if v, ok := chartNumber(p["ratio"]); ok && (v < 0.15 || v > 0.85) {
			return errors.New("Split.ratio must be 0.15..0.85")
		}
		for _, k := range []string{"height", "minA", "minB"} {
			if v, ok := chartNumber(p[k]); ok && (v < 0 || k == "height" && v == 0 || v > math.MaxFloat32) {
				return fmt.Errorf("invalid Split.%s", k)
			}
		}
	case "Popover":
		if s, ok := p["trigger"].(string); ok && strings.TrimSpace(s) == "" {
			return errors.New("Popover requires a nonempty trigger")
		}
	case "MediaList", "Table":
		for _, k := range []string{"rowKey", "itemKey"} {
			if s, ok := p[k].(string); ok && strings.TrimSpace(s) == "" {
				return fmt.Errorf("invalid %s.%s", n.Type, k)
			}
		}
		raw, _ := expr.Resolve(p["columns"], data)
		cols, _ := raw.([]any)
		for i, x := range cols {
			m, _ := x.(map[string]any)
			// Legacy column keys, aliases and application metadata are open-ended.
			if err := validateObject(m, columnFields, true); err != nil {
				return fmt.Errorf("Table.columns[%d]: %w", i, err)
			}
			if v, ok := chartNumber(m["precision"]); ok && v > 12 {
				return fmt.Errorf("Table.columns[%d].precision must be 0..12", i)
			}
			if v, ok := chartNumber(m["width"]); ok && (v <= 0 || v > math.MaxFloat32) {
				return fmt.Errorf("invalid Table.columns[%d].width", i)
			}
		}
	case "Tree", "Accordion", "Breadcrumbs":
		ids := map[string]bool{}
		count := 0
		var walk func(any, int) error
		walk = func(raw any, depth int) error {
			if chartBinding(raw) {
				raw, _ = expr.Resolve(raw, data)
				if raw == nil {
					return nil
				}
			}
			items, ok := raw.([]any)
			if !ok {
				return errors.New("expected array")
			}
			count += len(items)
			if count > MaxCardNodes || depth > MaxCardDepth/2 {
				return errors.New("item count or depth exceeded")
			}
			if n.Type == "Accordion" && (len(items) == 0 || len(n.Children) > 0 && len(n.Children) != len(items)) {
				return errors.New("expected one header per child or text sections")
			}
			for i, x := range items {
				if s, ok := x.(string); ok && n.Type == "Breadcrumbs" && strings.TrimSpace(s) != "" {
					continue
				}
				m, _ := x.(map[string]any)
				if err := validateObject(m, workspaceItems[n.Type], false); err != nil {
					return fmt.Errorf("[%d]: %w", i, err)
				}
				if id, ok := m["id"].(string); ok {
					if strings.TrimSpace(id) == "" || ids[id] {
						return fmt.Errorf("[%d]: blank or duplicate id %q", i, id)
					}
					ids[id] = true
				}
				if n.Type == "Accordion" && len(n.Children) == 0 && m["text"] == nil {
					return fmt.Errorf("[%d]: missing text", i)
				}
				if children := m["children"]; children != nil {
					if err := walk(children, depth+1); err != nil {
						return fmt.Errorf("[%d].children: %w", i, err)
					}
				}
			}
			return nil
		}
		if err := walk(p["items"], 1); err != nil {
			return fmt.Errorf("%s.items: %w", n.Type, err)
		}
	}
	return nil
}

func validateChartObject(key string, m map[string]any, fields map[string]PropSpec, kind any) error {
	if err := validateObject(m, fields, false); err != nil {
		return err
	}
	switch key {
	case "yAxis", "yAxisRight":
		lo, a := chartNumber(m["min"])
		hi, b := chartNumber(m["max"])
		if a && b && lo >= hi {
			return errors.New("min must be less than max")
		}
	case "bands":
		lo, a := chartNumber(m["from"])
		hi, b := chartNumber(m["to"])
		if a && b && lo >= hi {
			return errors.New("from must be less than to")
		}
	case "series":
		if m["type"] != nil {
			kind = m["type"]
		}
		data := m["data"]
		if data == nil {
			data = m["values"]
		}
		if m["low"] != nil || m["high"] != nil {
			if kind != "range" || data != nil || m["low"] == nil || m["high"] == nil {
				return errors.New("use both low and high for a range instead of data")
			}
			lo, _ := m["low"].([]any)
			hi, _ := m["high"].([]any)
			if chartBinding(m["low"]) || chartBinding(m["high"]) {
				return nil
			}
			if len(lo) != len(hi) {
				return errors.New("low/high length mismatch")
			}
			for i, l := range lo {
				if !validRange(l, hi[i]) {
					return fmt.Errorf("invalid range at %d", i)
				}
			}
			return nil
		}
		if data == nil {
			return errors.New("missing data or values")
		}
		return validateSamples(data, kind)
	}
	return nil
}

func validRange(l, h any) bool {
	lo, a := chartNumber(l)
	hi, b := chartNumber(h)
	return (a || chartBinding(l)) && (b || chartBinding(h)) && (!a || !b || lo <= hi)
}

func validateSamples(v, kind any) error {
	if chartBinding(v) {
		return nil
	}
	rows, ok := v.([]any)
	if !ok {
		return errors.New("expected sample array")
	}
	for i, row := range rows {
		if chartBinding(row) {
			continue
		}
		if kind != "range" {
			if m, ok := row.(map[string]any); ok {
				row = m["value"]
			}
			if _, ok := chartNumber(row); !ok && !chartBinding(row) {
				return fmt.Errorf("expected number or {value} at %d", i)
			}
			continue
		}
		switch x := row.(type) {
		case []any:
			if len(x) == 2 && validRange(x[0], x[1]) {
				continue
			}
		case map[string]any:
			if validRange(x["low"], x["high"]) {
				continue
			}
		}
		return fmt.Errorf("expected [low, high] or {low, high} at %d", i)
	}
	return nil
}
