package a2ui

import "fmt"

// Slots describes the child references a catalog component can contain.
// Only declared slots are traversed when rendering or authorizing events.
type Slots uint8

const (
	NoChildren Slots = iota
	SingleChild
	MultipleChildren
	TabChildren
	ModalChildren
)

// An event may constrain values selected from server-supplied options.
// Other context entries are user input, never an authorization grant.
type (
	eventFields   map[string]string
	componentInfo struct {
		cost   int
		units  string
		events []eventFields
	}
)

// The same catalog drives layout compilation, rendering and validation.
type inputKind uint8

const (
	noInput inputKind = iota
	textInput
	boolInput
	numberInput
	choiceInput
)

type componentSpec struct {
	input         inputKind
	slots         Slots
	extension     bool
	scene         bool
	dataDependent bool
	defaults      func(map[string]any)
	inspect       func(*Surface, Component, string, bool) (componentInfo, error)
}

var catalog = map[string]componentSpec{
	"Row":          {slots: MultipleChildren},
	"Column":       {slots: MultipleChildren},
	"List":         {slots: MultipleChildren},
	"Card":         {slots: SingleChild},
	"Tabs":         {slots: TabChildren},
	"Modal":        {slots: ModalChildren},
	"Button":       {slots: SingleChild, inspect: inspectButton},
	"ChoicePicker": {input: choiceInput, inspect: inspectChoices},
	"Text":         {},
	"Icon":         {},
	"Image":        {},
	"Video":        {},
	"AudioPlayer":  {},
	"Divider":      {},
	"TextField": {
		input: textInput,
	},
	"Slider":          {input: numberInput},
	"CheckBox":        {input: boolInput},
	"DateTimeInput":   {input: textInput},
	"Grid":            {extension: true, slots: MultipleChildren},
	"Collapsible":     {extension: true, slots: SingleChild},
	"Metric":          {extension: true},
	"Badge":           {extension: true},
	"Progress":        {extension: true},
	"Meter":           {extension: true},
	"CodeBlock":       {extension: true},
	"DiffView":        {extension: true},
	"Chart":           {extension: true, dataDependent: true, inspect: inspectChart},
	"Table":           {extension: true, dataDependent: true, inspect: inspectTable},
	Weather:           sceneSpec(nil),
	ProductComparison: sceneSpec(defaultProductAction),
	TravelPlan:        sceneSpec(nil),
	DataDashboard:     sceneSpec(nil),
}

func IsScene(kind string) bool { return catalog[kind].scene }

func inspectButton(*Surface, Component, string, bool) (componentInfo, error) {
	return componentInfo{events: []eventFields{nil}}, nil
}

func inspectChoices(_ *Surface, c Component, _ string, _ bool) (componentInfo, error) {
	return componentInfo{cost: arrayLength(c.Props["options"])}, nil
}

func inspectTable(s *Surface, c Component, scope string, _ bool) (componentInfo, error) {
	rows, _ := s.ResolveValue(c.Props["rows"], scope).([]any)
	columns := len(ParseTableColumns(c.Props["columns"]))
	if columns == 0 && len(rows) > 0 {
		first, _ := rows[0].(map[string]any)
		columns = len(first)
	}
	return componentInfo{
		cost:   max(1, columns) * max(1, len(rows)),
		units:  fmt.Sprintf("%d rows x %d columns", len(rows), columns),
		events: []eventFields{nil},
	}, nil
}

func inspectChart(s *Surface, c Component, scope string, _ bool) (componentInfo, error) {
	series := ParseChartSeries(s.ResolveValue(c.Props["series"], scope))
	if len(series) == 0 {
		series = []ChartSeries{{Values: c.Props["values"]}}
	}
	points := 0
	for _, item := range series {
		points = max(points, arrayLength(s.ResolveValue(item.Values, scope)))
	}
	facts := componentInfo{
		cost:  len(series) * max(1, points),
		units: fmt.Sprintf("%d series x %d points", len(series), points),
	}
	_, err := s.ResolveChart(c, scope)
	return facts, err
}

func knownCatalog(id string) bool { return id == BasicCatalogID || id == PicoClawCatalogID }

func validateCatalogs(components []Component, defaultID string) error {
	for _, c := range components {
		id := defaultID
		if value, ok := c.Props["@catalogId"]; ok {
			id, _ = value.(string)
		}
		if !knownCatalog(id) {
			return fmt.Errorf("component %q has missing or unsupported catalog %q", c.ID, id)
		}
		spec, ok := catalog[c.Component]
		if !ok {
			return fmt.Errorf("unsupported A2UI component %q", c.Component)
		}
		if spec.extension && id != PicoClawCatalogID {
			return fmt.Errorf("%s requires the PicoClaw catalog", c.Component)
		}
	}
	return nil
}
