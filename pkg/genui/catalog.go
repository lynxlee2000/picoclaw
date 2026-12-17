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

var catalog = map[string]string{
	"Stack":       "dir gap wrap align justify padding",
	"Grid":        "cols minWidth gap",
	"Overlay":     "background scrim",
	"ScrollRow":   "width gap hint",
	"Tabs":        "path labels tabs",
	"Collapsible": "title open path",
	"Modal":       "title open path trigger",
	"Divider":     "text",
	"Text":        "text role tabular markdown",
	"Metric":      "label value unit delta icon sparkline",
	"Badge":       "text icon style",
	"Callout":     "title text icon",
	"Timeline":    "items",
	"Image":       "url ratio fit radius caption alt",
	"Graphic":     "viewBox elements",
	"Progress":    "value min max label percent",
	"Meter":       "value min max label thresholds",
	"Chart":       "kind series data labels stacked referenceLine",
	"Table":       "columns rows sortable searchable",
	"Code":        "code language",
	"Diff":        "before after mode diff",
	"Media":       "url kind poster caption",
	"Button":      "text icon variant disabled loading",
	"TextField":   "path label placeholder multiline kind disabled",
	"Choice":      "path label options multiple style disabled",
	"Switch":      "path label disabled",
	"CheckBox":    "path label disabled",
	"Slider":      "path label min max step disabled",
	"Stepper":     "path label min max step disabled",
	"DateTime":    "path label kind disabled",
}
var enums = map[string]string{
	"surface":        "default tinted hero outlined plain",
	"accent":         "brand blue emerald amber rose violet slate",
	"dir":            "col row",
	"gap":            "none xs sm md lg",
	"tone":           "default muted accent success warning danger",
	"role":           "display title heading body caption mono",
	"variant":        "primary secondary ghost danger",
	"ratio":          "16:9 4:3 1:1 21:9",
	"Badge.style":    "soft solid outline",
	"Choice.style":   "chips segmented radio dropdown",
	"Chart.kind":     "bar line area pie donut sparkline",
	"Media.kind":     "audio video",
	"DateTime.kind":  "date time datetime",
	"TextField.kind": "text number password multiline",
	"Diff.mode":      "unified split",
}
var required = map[string]string{
	"Text":     "text",
	"Metric":   "value",
	"Badge":    "text",
	"Timeline": "items",
	"Image":    "url",
	"Graphic":  "viewBox elements",
	"Progress": "value",
	"Meter":    "value",
	"Chart":    "kind",
	"Table":    "columns rows",
	"Code":     "code",
	"Media":    "url",
	"Button":   "text",
	"Choice":   "path options",
}

func (c CardDoc) Validate() error {
	if c.Surface != "" && !one(c.Surface, enums["surface"]) || c.Accent != "" && !one(c.Accent, enums["accent"]) {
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
		if !ok || d > MaxCardDepth || count > MaxCardNodes || n.Weight < 0 || ids[n.ID] || len(n.Children) > 0 && !one(n.Type, "Stack Grid Overlay ScrollRow Tabs Collapsible Modal") {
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
		if n.Action != nil && !n.Action.valid(0) {
			return errors.New("invalid action")
		}
		for _, k := range strings.Fields(required[n.Type]) {
			if n.Props[k] == nil {
				return fmt.Errorf("%s requires %s", n.Type, k)
			}
		}
		if one(n.Type, "TextField Choice Switch CheckBox Slider Stepper DateTime") && n.Props["path"] == nil {
			return errors.New("input needs path")
		}
		for k, v := range n.Props {
			if !one(k, props+" surface accent tone span slot") {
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
			if err := literalProperty(n.Type, k, v); err != nil {
				return err
			}
			list := enums[k]
			if list == "" {
				list = enums[n.Type+"."+k]
			}
			if list != "" && !one(s, list) {
				return fmt.Errorf("invalid %s", k)
			}
			if k == "cols" || k == "span" {
				if !one(fmt.Sprint(v), "1 2 3 4 5 6") {
					return errors.New("invalid grid width")
				}
			}
			if k == "url" || k == "poster" {
				if LinkURL(s) == "" || !strings.HasPrefix(s, "https://") && !strings.HasPrefix(s, "http://") {
					return errors.New("invalid asset URL")
				}
			}
			if one(k, "series sparkline items thresholds columns rows options labels tabs") {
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
		for k, y := range x {
			if k == "@" || k == "$" {
				if len(x) != 1 {
					return errors.New("ambiguous binding")
				}
				return expr.Check(x)
			}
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

func (n Node) accepts(name string) bool {
	return n.Action != nil && n.Action.accepts(name) || slices.ContainsFunc(n.Children, func(ch Node) bool { return ch.accepts(name) })
}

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
	switch {
	case one(k, "wrap tabular markdown stacked sortable searchable disabled loading multiple multiline percent open"):
		if _, ok := v.(bool); !ok {
			return invalid
		}
	case one(k, "label text title caption icon code language diff before after placeholder alt unit trigger"):
		if _, ok := v.(string); !ok {
			return invalid
		}
	case one(k, "min max step minWidth width cols span") || k == "value" && one(typ, "Meter Progress"):
		switch v.(type) {
		case int, int32, int64, float32, float64, json.Number:
		default:
			return invalid
		}
		n, err := strconv.ParseFloat(fmt.Sprint(v), 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || one(k, "step minWidth width") && n <= 0 {
			return invalid
		}
	case k == "items":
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
