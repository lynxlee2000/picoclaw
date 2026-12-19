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
		if n.Type == "Diff" && n.Props["diff"] == nil && (n.Props["before"] == nil || n.Props["after"] == nil) {
			return errors.New("Diff requires diff or before and after")
		}
		if n.Type == "Chart" && n.Props["data"] == nil && n.Props["series"] == nil {
			return errors.New("Chart requires data or series")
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
			if k == "path" {
				if _, e := expr.Tokens(s); s == "" || e != nil {
					return expr.ErrPath
				}
			}
			if m, ok := v.(map[string]any); ok && (m["@"] != nil || m["$"] != nil) {
				continue
			}
			// v1 persisted Overlay.scrim as a boolean.
			if _, legacy := v.(bool); legacy && k == "scrim" {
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
