package a2ui

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"strconv"
	"strings"
)

// These PicoClaw catalog components are self-contained. Their records are
// data, not arbitrary child components. Resolve them identically on the
// Gateway and the client, including when an update changes only the model.
const (
	Weather           = "Weather"
	ProductComparison = "ProductComparison"
	TravelPlan        = "TravelPlan"
	DataDashboard     = "DataDashboard"

	// SelectOption is the default event for a compact comparison.
	SelectOption = "select_option"
)

func sceneSpec(defaults func(map[string]any)) componentSpec {
	return componentSpec{extension: true, scene: true, defaults: defaults, dataDependent: true, inspect: inspectScene}
}

func defaultProductAction(props map[string]any) {
	if label, ok := props["selectLabel"].(string); ok && strings.TrimSpace(label) != "" && props["action"] == nil {
		props["action"] = map[string]any{"event": map[string]any{"name": SelectOption}}
	}
}

func inspectScene(s *Surface, c Component, scope string, static bool) (componentInfo, error) {
	scene, err := s.resolveScene(c, scope, static)
	return componentInfo{cost: scene.cost, events: scene.events}, err
}

type Scene struct {
	Title, Subtitle, Note, Cover string
	Current                      Forecast
	Forecast                     []Forecast
	Details                      []Fact
	Products                     []Product
	SelectLabel                  string
	Days                         []TravelDay
	// Reuse the existing Metric, Progress and Chart properties.
	Metrics, Charts []map[string]any
	Goal            map[string]any
	cost            int
	events          []eventFields
}

type (
	Fact     struct{ Label, Value string }
	Forecast struct {
		Label, Temperature, Condition, Icon, Rain, Wind string
		Highlight                                       bool
	}
)

type Product struct {
	ID, Name, Price, Image, Summary, Badge string
	Recommended                            bool
	Specs                                  []Fact
}
type TravelDay struct {
	Label string
	Stops []TravelStop
}
type TravelStop struct {
	Time, Title, Location, Detail, Cost, Image string
}

type sceneReader struct {
	static bool
	s      *Surface
	scope  string
	err    error
	cost   int
}

func (r *sceneReader) fail(msg string) {
	if r.err == nil {
		r.err = errors.New(msg)
	}
}

func (r *sceneReader) deferred(raw any) bool {
	if !r.static {
		return false
	}
	_, bound := r.s.BindingPath(raw, r.scope)
	_, call := ParseFunctionCall(raw)
	return bound || call
}

func (r *sceneReader) text(row map[string]any, key string) string {
	if r.deferred(row[key]) {
		return ""
	}
	v := r.s.ResolveValue(row[key], r.scope)
	switch v.(type) {
	case nil:
		return ""
	case string, float64, int, int64, float32:
		return strings.TrimSpace(valueToString(v))
	default:
		r.fail(key + " must resolve to text or a number")
		return ""
	}
}

// Missing bindings may be populated in the next data-model message.
func (r *sceneReader) required(row map[string]any, key string) string {
	text := r.text(row, key)
	if text == "" && !r.deferred(row[key]) {
		if _, bound := r.s.BindingPath(row[key], r.scope); !bound {
			r.fail(key + " is required")
		}
	}
	return text
}

// A binding may be pending or intentionally cleared. An empty literal has
// no later value to render, so it cannot satisfy a required collection.
func hasRows(raw any) bool {
	if rows, ok := raw.([]any); ok {
		return len(rows) != 0
	}
	return raw != nil
}

func (r *sceneReader) rows(row map[string]any, key string, limit int) []map[string]any {
	src := r.s.ResolveValue(row[key], r.scope)
	if src == nil || r.err != nil {
		return nil
	}
	items, ok := src.([]any)
	if !ok {
		r.fail(key + " must be an array")
		return nil
	}
	if len(items) > limit {
		r.err = fmt.Errorf("%w: %s has more than %d entries", ErrLimit, key, limit)
		return nil
	}
	r.cost += len(items)
	out := make([]map[string]any, 0, len(items))
	for _, v := range items {
		m, ok := v.(map[string]any)
		if !ok {
			r.fail(key + " must contain objects")
			return nil
		}
		out = append(out, m)
	}
	return out
}

func (r *sceneReader) facts(row map[string]any, key string) []Fact {
	rows := r.rows(row, key, 12)
	facts := make([]Fact, 0, len(rows))
	for _, m := range rows {
		facts = append(facts, Fact{Label: r.required(m, "label"), Value: r.required(m, "value")})
	}
	return facts
}

func (r *sceneReader) forecast(m map[string]any) Forecast {
	return Forecast{
		Label: r.text(m, "label"), Temperature: r.text(m, "temperature"), Condition: r.text(m, "condition"),
		Icon: r.text(m, "icon"), Rain: r.text(m, "rain"), Wind: r.text(m, "wind"),
		Highlight: r.s.ResolveBool(m["highlight"], r.scope),
	}
}

// ResolveScene reads a scene at its template scope without modifying the
// component or its data. Unresolved lists can arrive in a later model update.
func (s *Surface) ResolveScene(c Component, scope string) (Scene, error) {
	return s.resolveScene(c, scope, false)
}

func (s *Surface) resolveScene(c Component, scope string, static bool) (Scene, error) {
	r := sceneReader{s: s, scope: scope, static: static}
	p := c.Props
	scene := Scene{
		Title:    r.required(p, "title"),
		Subtitle: r.text(p, "subtitle"),
		Note:     r.text(p, "note"),
		Cover:    r.text(p, "cover"),
	}
	switch c.Component {
	case Weather:
		scene.Current = r.forecast(p)
		scene.Details = r.facts(p, "details")
		for _, m := range r.rows(p, "forecast", 24) {
			f := r.forecast(m)
			f.Label = r.required(m, "label")
			scene.Forecast = append(scene.Forecast, f)
		}
		if p["temperature"] == nil && p["condition"] == nil && p["rain"] == nil && p["wind"] == nil &&
			!hasRows(p["forecast"]) &&
			!hasRows(p["details"]) {
			r.fail("include current conditions or forecast")
		}
	case ProductComparison:
		if !hasRows(p["items"]) {
			r.fail("items is required")
		}
		scene.SelectLabel = r.text(p, "selectLabel")
		selectable := p["action"] != nil
		if selectable {
			if a, ok := ParseAction(p["action"]); !ok || a.Event == nil {
				r.fail("selection requires action.event.name")
			}
		}
		seen := map[string]bool{}
		for _, m := range r.rows(p, "items", 12) {
			item := Product{
				ID: r.text(m, "id"), Name: r.required(m, "name"), Price: r.text(m, "price"),
				Image: r.text(m, "image"), Summary: r.text(m, "summary"), Badge: r.text(m, "badge"),
				Recommended: s.ResolveBool(m["recommended"], scope), Specs: r.facts(m, "specs"),
			}
			if selectable && !r.deferred(m["id"]) {
				if item.ID == "" || len(item.ID) > MaxIDBytes || seen[item.ID] {
					r.fail("selectable items require unique nonempty ids")
				}
				seen[item.ID] = true
			}
			if selectable {
				scene.events = append(scene.events, item.selectionFields())
			}
			scene.Products = append(scene.Products, item)
		}
	case TravelPlan:
		if !hasRows(p["stops"]) && !hasRows(p["days"]) {
			r.fail("stops or days is required")
		}
		if p["days"] != nil && p["stops"] != nil {
			r.fail("provide days or stops, not both")
		}
		if p["stops"] != nil {
			// Group the flat itinerary by first appearance, preserving stop order.
			byLabel := make(map[string]int)
			for _, stop := range r.rows(p, "stops", 31*24) {
				label := r.required(stop, "day")
				index, ok := byLabel[label]
				if !ok {
					if len(scene.Days) >= 31 {
						return Scene{}, LimitError("travel days", len(scene.Days)+1, 31)
					}
					index = len(scene.Days)
					byLabel[label] = index
					scene.Days = append(scene.Days, TravelDay{Label: label})
					r.cost++
				}
				day := &scene.Days[index]
				if len(day.Stops) >= 24 {
					return Scene{}, LimitError("stops in a day", len(day.Stops)+1, 24)
				}
				day.Stops = append(day.Stops, r.stop(stop))
			}
		} else {
			for _, m := range r.rows(p, "days", 31) {
				day := TravelDay{Label: r.required(m, "label")}
				if !hasRows(m["stops"]) {
					r.fail("each day needs stops")
				}
				for _, stop := range r.rows(m, "stops", 24) {
					day.Stops = append(day.Stops, r.stop(stop))
				}
				scene.Days = append(scene.Days, day)
			}
		}
	case DataDashboard:
		if !hasRows(p["metrics"]) && !hasRows(p["charts"]) {
			r.fail("include metrics or charts")
		}
		scene.Metrics = r.rows(p, "metrics", 8)
		for _, m := range scene.Metrics {
			r.required(m, "label")
			r.required(m, "value")
		}
		if raw := s.ResolveValue(p["goal"], scope); raw != nil {
			goal, ok := raw.(map[string]any)
			if !ok || goal["max"] == nil || goal["value"] == nil {
				r.fail("goal needs numeric value and max")
			} else {
				scene.Goal = maps.Clone(goal)
				for _, key := range []string{"value", "max"} {
					resolved := s.ResolveValue(goal[key], scope)
					num, numOK := sceneNumber(resolved)
					if !numOK || (key == "max" && num <= 0) {
						r.fail("goal needs numeric value and positive max")
						continue
					}
					scene.Goal[key] = num
				}
			}
		}
		scene.Charts = r.rows(p, "charts", 6)
		for i, chart := range scene.Charts {
			r.required(chart, "title")
			scene.Charts[i] = maps.Clone(chart)
			r.chart(scene.Charts[i])
		}
	default:
		return Scene{}, fmt.Errorf("unknown scene %q", c.Component)
	}
	if r.err != nil {
		return Scene{}, fmt.Errorf("%s %q: %w", c.Component, c.ID, r.err)
	}
	scene.cost = r.cost
	return scene, nil
}

func (r *sceneReader) stop(m map[string]any) TravelStop {
	return TravelStop{
		Title:    r.required(m, "title"),
		Time:     r.text(m, "time"),
		Location: r.text(m, "location"),
		Detail:   r.text(m, "detail"),
		Cost:     r.text(m, "cost"),
		Image:    r.text(m, "image"),
	}
}

// Stored charts can bind to text fields. Accept finite decimal values
// while leaving the original binding and its type untouched.
func sceneNumber(v any) (float64, bool) {
	if text, ok := v.(string); ok {
		n, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		return n, err == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
	}
	n, ok := toFloat64(v)
	return n, ok && !math.IsNaN(n) && !math.IsInf(n, 0)
}

// ResolveChart validates the same properties for standalone charts and
// dashboard charts. Only the resolved copy is normalized.
func (s *Surface) ResolveChart(c Component, scope string) (map[string]any, error) {
	r := sceneReader{s: s, scope: scope}
	props := maps.Clone(c.Props)
	r.chart(props)
	if r.err != nil {
		return nil, fmt.Errorf("Chart %q: %w", c.ID, r.err)
	}
	return props, nil
}

func (r *sceneReader) chart(m map[string]any) {
	labels := 0
	if resolved := r.s.ResolveValue(m["labels"], r.scope); resolved != nil {
		switch items := resolved.(type) {
		case []any:
			names := make([]string, len(items))
			for i, item := range items {
				names[i] = valueToString(item)
			}
			m["labels"] = names
			labels = len(names)
		case []string:
			m["labels"] = items
			labels = len(items)
		default:
			r.fail("chart labels must be an array")
			return
		}
	}
	variant, valid := m["variant"].(string)
	if !valid && m["variant"] != nil {
		r.fail("chart variant must be a string")
		return
	}
	switch variant {
	case "", "bar", "line", "area", "pie", "donut":
	default:
		r.fail("unknown chart variant, use bar, line, area, pie or donut")
		return
	}
	rows := []map[string]any{m}
	if m["series"] != nil {
		if m["values"] != nil || variant == "pie" || variant == "donut" {
			r.fail("use only values for a single series or pie chart")
			return
		}
		if !hasRows(m["series"]) {
			r.fail("chart needs at least one series")
			return
		}
		rows = r.rows(m, "series", 12)
		series := make([]any, len(rows))
		for i, row := range rows {
			rows[i] = maps.Clone(row)
			series[i] = rows[i]
		}
		m["series"] = series
	}
	// The renderer allocates a rectangular series matrix including gaps.
	points := 0
	for _, row := range rows {
		if row["values"] == nil {
			r.fail("chart needs values or series")
			return
		}
		v := r.s.ResolveValue(row["values"], r.scope)
		if v == nil {
			continue
		}
		n := arrayLength(v)
		if n > MaxRenderNodes {
			r.err = LimitError("chart points", n, MaxRenderNodes)
			return
		}
		values, err := chartNumbers(v)
		if err != nil {
			r.fail(err.Error())
			return
		}
		row["values"] = values
		if n == 0 {
			r.fail("chart values must be an array of numbers")
			return
		}
		if labels != 0 && labels != n {
			r.fail(fmt.Sprintf("chart has %d labels and %d values; provide one value per label", labels, n))
			return
		}
		points = max(points, n)
	}
	r.cost += len(rows) * points
}

func (p Product) selectionFields() eventFields {
	return eventFields{"selectedId": p.ID, "selectedName": p.Name}
}

// Selection binds a declared event to a specific option. Never mutate the
// shared event context or interpret row data as an executable action.
func (p Product) Selection(action *EventAction) *EventAction {
	event := *action
	event.Context = maps.Clone(action.Context)
	if event.Context == nil {
		event.Context = map[string]any{}
	}
	for key, value := range p.selectionFields() {
		event.Context[key] = value
	}
	return &event
}
