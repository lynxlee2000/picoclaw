package a2ui

import (
	"crypto/rand"
	"fmt"
	"maps"
	"strings"
)

// layoutBuilder lowers an inline tree to normal catalog components. The
// client and the saved transcript only ever see the A2UI wire format.
type layoutBuilder struct {
	prefix  string
	preview bool
	nodes   []Component
	byID    map[string]Component
	fields  map[string]any
	err     error
}

func layoutRoot(raw []any) map[string]any {
	root := map[string]any{"component": "Card", "children": raw}
	if len(raw) == 1 {
		if single, ok := raw[0].(map[string]any); ok {
			if IsScene(literal(single["component"])) || single["component"] == "Card" {
				return single
			}
		}
	}
	return root
}

// CompileLayout lowers an inline catalog layout to an atomic creation or
// replacement. A top-level card or self-contained scene supplies its own
// surface root. Other layouts use a card as their container.
func CompileLayout(raw []any, target string) ([]ServerMessage, error) {
	// New IDs keep delayed clicks from targeting a different button after
	// replacement. The root and the surface instance stay in place.
	b := layoutBuilder{prefix: rand.Text(), fields: make(map[string]any)}
	b.node(layoutRoot(raw), "r", 0)
	if b.err != nil {
		return nil, b.err
	}
	// Keep drafts from the previous step out of a new field with the same
	// name, even when both fields have the same initial value.
	data := map[string]any{b.prefix: b.fields}
	if target == "" {
		create := &CreateSurface{
			SurfaceID: "layout-" + b.prefix, CatalogID: PicoClawCatalogID,
			Components: b.nodes, DataModel: map[string]any{"_layout": data},
		}
		return []ServerMessage{{Version: Version, CreateSurface: create}}, nil
	}
	// A raw surface can omit its default catalog. Preserve its non-form data.
	for _, node := range b.nodes {
		node.Props["@catalogId"] = PicoClawCatalogID
	}
	return []ServerMessage{
		{
			Version:         Version,
			UpdateDataModel: &UpdateDataModel{SurfaceID: target, Path: "/_layout", Value: data},
		},
		{
			Version:          Version,
			UpdateComponents: &UpdateComponents{SurfaceID: target, Replace: true, Components: b.nodes},
		},
	}, nil
}

func (b *layoutBuilder) fail(msg string) {
	if b.err == nil {
		b.err = fmt.Errorf("invalid layout: %s", msg)
	}
}

func (b *layoutBuilder) children(raw any, path string, depth int) []string {
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		b.fail("children must be a nonempty array of components")
		return nil
	}
	if !b.preview && len(items) > MaxComponents-len(b.nodes) {
		b.err = LimitError("layout components", len(items)+len(b.nodes), MaxComponents)
		return nil
	}
	ids := make([]string, 0, len(items))
	for i, item := range items {
		if b.preview && len(b.nodes) >= MaxComponents {
			break
		}
		if id := b.node(item, fmt.Sprintf("%s-%d", path, i), depth); id != "" {
			ids = append(ids, id)
		}
		if b.err != nil {
			break
		}
	}
	if b.preview && len(ids) == 0 {
		b.fail("no valid children yet")
		return nil
	}
	return ids
}

// A single-child slot can take either an inline child or a group.
func (b *layoutBuilder) body(m map[string]any, path string, depth int) string {
	if text, ok := m["text"]; ok {
		if m["child"] != nil || m["children"] != nil || literal(text) == "" {
			b.fail("use text or nested content, not both")
			return ""
		}
		delete(m, "text")
		return b.node(map[string]any{"component": "Text", "text": text}, path+"-t", depth)
	}
	if children, ok := m["children"]; ok {
		if m["child"] != nil {
			b.fail("use child or children, not both")
			return ""
		}
		delete(m, "children")
		return b.node(map[string]any{"component": "Column", "children": children}, path+"-col", depth)
	}
	return b.node(m["child"], path+"-c", depth)
}

func (b *layoutBuilder) node(raw any, path string, depth int) string {
	if b.err != nil {
		return ""
	}
	if depth >= MaxRenderDepth {
		if !b.preview {
			b.err = LimitError("layout depth", depth+1, MaxRenderDepth)
		}
		return ""
	}
	if len(b.nodes) >= MaxComponents {
		if !b.preview {
			b.err = LimitError("layout components", len(b.nodes)+1, MaxComponents)
		}
		return ""
	}
	input, _ := raw.(map[string]any)
	kind, _ := input["component"].(string)
	if kind == "" {
		if !b.preview {
			b.fail("each node needs a component name, not an ID")
		}
		return ""
	}
	m := maps.Clone(input)
	id := fmt.Sprintf("%s-%d", b.prefix, len(b.nodes))
	if b.preview {
		id = b.prefix + "-" + path
	}
	if depth == 0 {
		id = "root"
	}
	if len(id) > MaxIDBytes {
		return ""
	}
	m["id"] = id
	delete(m, "@catalogId")
	spec, known := catalog[kind]
	if !known {
		if !b.preview {
			b.fail("unsupported component " + kind)
		}
		return ""
	}
	slots := spec.slots
	if m["child"] != nil && slots != SingleChild ||
		m["children"] != nil && slots != MultipleChildren && slots != SingleChild {
		if !b.preview {
			b.fail("unexpected child or children on " + kind)
		}
		return ""
	}
	index := len(b.nodes)
	b.nodes = append(b.nodes, Component{})
	rollbackPreview := func() string {
		for _, comp := range b.nodes[index:] {
			if comp.ID != "" {
				delete(b.byID, comp.ID)
			}
		}
		b.nodes = b.nodes[:index]
		b.err = nil
		return ""
	}
	switch slots {
	case MultipleChildren:
		m["children"] = b.children(m["children"], path, depth+1)
	case SingleChild:
		if kind == "Button" {
			b.button(m, path, depth)
			break
		}
		if kind == "Collapsible" && literal(m["title"]) == "" {
			b.fail("Collapsible needs a title")
		}
		childID := b.body(m, path, depth+1)
		if b.preview && childID == "" {
			return rollbackPreview()
		}
		m["child"] = childID
	case TabChildren:
		tabs, _ := m["tabs"].([]any)
		if len(tabs) == 0 {
			b.fail("Tabs needs a nonempty tabs array")
			break
		}
		if !b.preview && len(tabs) > MaxComponents-len(b.nodes) {
			b.err = LimitError("layout components including tabs", len(b.nodes)+len(tabs), MaxComponents)
			break
		}
		out := make([]any, 0, len(tabs))
		for i, item := range tabs {
			tab, _ := item.(map[string]any)
			if literal(tab["title"]) == "" {
				if b.preview {
					continue
				}
				b.fail("each tab needs a title")
				break
			}
			childID := b.body(maps.Clone(tab), fmt.Sprintf("%s-tab%d", path, i), depth+1)
			if b.err != nil {
				break
			}
			if b.preview && childID == "" {
				continue
			}
			out = append(out, map[string]any{"title": tab["title"], "child": childID})
		}
		if b.preview && len(out) == 0 {
			return rollbackPreview()
		}
		m["tabs"] = out
	case ModalChildren:
		// A trigger opens local content and must not submit form values.
		trigger := literal(m["trigger"])
		if trigger == "" {
			b.fail("Modal needs a trigger label")
			break
		}
		triggerIndex := len(b.nodes)
		triggerID := b.node(map[string]any{"component": "Button", "text": trigger, "variant": "borderless"}, path+"-tr", depth+1)
		if b.err != nil || triggerID == "" {
			break
		}
		delete(b.nodes[triggerIndex].Props, "action")
		contentID := b.node(m["content"], path+"-mc", depth+1)
		if b.preview && contentID == "" {
			return rollbackPreview()
		}
		m["trigger"] = triggerID
		m["content"] = contentID
	default:
		if spec.input != noInput {
			b.field(kind, spec.input, m)
		}
		if kind == "Text" && m["text"] == nil {
			b.fail("Text needs text")
		}
	}
	if b.err != nil {
		if b.preview {
			return rollbackPreview()
		}
		return ""
	}
	if spec.defaults != nil {
		spec.defaults(m)
	}
	comp, err := ParseComponent(m)
	if err != nil {
		if b.preview {
			return rollbackPreview()
		}
		b.err = err
		return ""
	}
	if b.preview {
		if err := validateCatalogs([]Component{comp}, PicoClawCatalogID); err != nil {
			return rollbackPreview()
		}
		if spec.inspect != nil {
			tmp := &Surface{
				Version:    Version,
				CatalogID:  PicoClawCatalogID,
				Components: b.byID,
				Data:       map[string]any{"_layout": map[string]any{b.prefix: b.fields}},
			}
			if _, err := spec.inspect(tmp, comp, "/", false); err != nil {
				return rollbackPreview()
			}
		}
		b.byID[id] = comp
	}
	b.nodes[index] = comp
	return id
}

func (b *layoutBuilder) button(m map[string]any, path string, depth int) {
	if m["child"] != nil || m["children"] != nil {
		b.fail("Button takes text for its label")
		return
	}
	label := literal(m["text"])
	if _, alias := m["label"]; alias {
		b.fail("Button uses text for its label")
		return
	}
	if label == "" {
		b.fail("Button needs text")
		return
	}
	delete(m, "text")
	childID := b.node(map[string]any{"component": "Text", "text": label}, path+"-lbl", depth+1)
	if childID == "" {
		b.fail("Button label failed")
		return
	}
	m["child"] = childID
	if m["variant"] == nil {
		m["variant"] = "primary"
	}
	if b.preview {
		delete(m, "event")
		delete(m, "url")
		delete(m, "action")
		return
	}
	b.buttonAction(m, label)
}

// A URL is local. A named submit includes the same fields as the default
// button. Preserve additional event context without modifying tool input.
func (b *layoutBuilder) buttonAction(m map[string]any, label string) {
	event, link, action := m["event"], m["url"], m["action"]
	delete(m, "event")
	delete(m, "url")
	if event != nil && (link != nil || action != nil) || link != nil && action != nil {
		b.fail("Button takes only one of event, url or action")
		return
	}
	if link != nil {
		target := LinkURL(literal(link))
		if target == "" {
			b.fail("Button url needs a valid http, https, mailto or tel destination")
			return
		}
		m["action"] = map[string]any{
			"functionCall": map[string]any{"@call": "openUrl", "args": map[string]any{"url": target}},
		}
		return
	}

	ev := map[string]any{"name": SubmitLayout}
	if event != nil {
		ev["name"] = literal(event)
	} else if action != nil {
		parsed, ok := ParseAction(action)
		if !ok {
			b.fail("Button action needs event.name or an openUrl functionCall")
			return
		}
		if parsed.FunctionCall != nil {
			if parsed.FunctionCall.Call != "openUrl" || LinkURL(literal(parsed.FunctionCall.Args["url"])) == "" {
				b.fail("use an openUrl functionCall with a valid URL")
			}
			return
		}
		ev["name"] = parsed.Event.Name
		if parsed.Event.UserMessage != nil {
			ev["userMessage"] = parsed.Event.UserMessage
		}
		ev["context"] = parsed.Event.Context
	}
	name := literal(ev["name"])
	if name == "" || len(name) > MaxIDBytes {
		b.fail("Button event needs a short, nonempty name")
		return
	}
	ev["name"] = name
	ctx := map[string]any{}
	if extra, ok := ev["context"].(map[string]any); ok {
		maps.Copy(ctx, extra)
	}
	ctx["button"] = label
	ctx["fields"] = map[string]any{"@path": "/_layout/" + b.prefix}
	ev["context"] = ctx
	m["action"] = map[string]any{"event": ev}
}

func literal(raw any) string {
	s, _ := raw.(string)
	return strings.TrimSpace(s)
}

func (b *layoutBuilder) field(kind string, input inputKind, m map[string]any) {
	label := literal(m["label"])
	name := literal(m["field"])
	if name == "" {
		name = label
	}
	if label == "" || len(name) > MaxIDBytes {
		b.fail(kind + " needs a label and a short field name")
		return
	}
	if _, dup := b.fields[name]; dup {
		b.fail("duplicate field " + name)
		return
	}
	delete(m, "field")
	value := m["value"]
	switch input {
	case boolInput:
		if value == nil {
			value = false
		}
		if _, ok := value.(bool); !ok {
			if b.preview {
				value = false
			} else {
				b.fail("CheckBox value must be a boolean")
			}
		}
	case choiceInput:
		options, _ := m["options"].([]any)
		if len(options) > MaxRenderNodes {
			b.err = LimitError("choice options", len(options), MaxRenderNodes)
			return
		}
		if len(options) == 0 {
			b.fail("ChoicePicker needs a list of options")
			return
		}
		parsedOpts := ParseChoiceOptions(options)
		choices := make(map[string]bool, len(parsedOpts))
		var validOpts []any
		for _, option := range parsedOpts {
			if b.preview && (option.Value == "" || choices[option.Value]) {
				continue
			}
			choices[option.Value] = true
			if b.preview {
				validOpts = append(validOpts, map[string]any{"label": option.Label, "value": option.Value})
			}
		}
		if b.preview {
			if len(validOpts) == 0 {
				b.fail("ChoicePicker needs a valid option")
				return
			}
			m["options"] = validOpts
		} else if len(choices) != len(options) {
			b.fail("each choice needs a unique nonempty string value")
			return
		}
		if m["displayStyle"] == nil {
			m["displayStyle"] = "chips"
		}
		if value == nil {
			value = []any{}
		}
		if s, ok := value.(string); ok {
			value = []any{s}
		}
		values, ok := value.([]any)
		if !ok {
			if b.preview {
				values = []any{}
			} else {
				b.fail("ChoicePicker value must be a list")
				return
			}
		}
		if b.preview {
			filtered := make([]any, 0, len(values))
			for _, v := range values {
				if key, ok := v.(string); ok && choices[key] {
					filtered = append(filtered, key)
				}
			}
			value = filtered
		} else {
			for _, v := range values {
				key, ok := v.(string)
				if !ok || !choices[key] {
					b.fail("ChoicePicker value must match an option")
					return
				}
			}
		}
	case numberInput:
		if value == nil {
			value = m["min"]
		}
		if value == nil {
			value = 0
		}
		if _, ok := toFloat64(value); !ok {
			if b.preview {
				value = 0
			} else {
				b.fail("Slider value must be numeric")
			}
		}
	case textInput:
		if value == nil {
			value = ""
		}
		if _, ok := value.(string); !ok {
			if b.preview {
				value = ""
			} else {
				b.fail(kind + " value must be text")
			}
		}
	}
	b.fields[name] = value
	m["value"] = map[string]any{"@path": JoinPointer("/_layout/"+b.prefix, name)}
	if raw, required := m["required"]; required && !b.preview {
		msg := literal(raw)
		if msg == "" || m["@checks"] != nil {
			b.fail("required needs an error message and cannot replace explicit checks")
			return
		}
		condition := map[string]any{"@call": "required", "args": map[string]any{"value": m["value"]}}
		m["@checks"] = []any{map[string]any{"condition": condition, "message": msg}}
	}
	delete(m, "required")
}
