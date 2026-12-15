// Package a2ui implements A2UI 1.0 interactive surfaces:
// wire message types, RFC 6901 JSON Pointer data-model operations, Basic Catalog
// functions, validation, and Surface state management.
package a2ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// SubmitLayout is the default event for an inline form button.
const SubmitLayout = "submit_layout"

const (
	// Version is the only supported A2UI wire version.
	Version           = "1.0"
	BasicCatalogID    = "https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"
	PicoClawCatalogID = "https://picoclaw.dev/a2ui/v1_0/catalog.json"
)

func SupportedVersion(version string) bool {
	return version == Version
}

// ServerMessage is a single server-to-client A2UI envelope.
// Exactly one of CreateSurface, UpdateComponents, UpdateDataModel, or DeleteSurface is set.
type ServerMessage struct {
	Version          string            `json:"version"`
	CreateSurface    *CreateSurface    `json:"createSurface,omitempty"`
	UpdateComponents *UpdateComponents `json:"updateComponents,omitempty"`
	UpdateDataModel  *UpdateDataModel  `json:"updateDataModel,omitempty"`
	DeleteSurface    *DeleteSurface    `json:"deleteSurface,omitempty"`
}

// CreateSurface initializes a new UI surface.
type CreateSurface struct {
	// InstanceID is assigned by the Gateway, independently of the model's surface ID.
	InstanceID    string         `json:"instanceId,omitempty"`
	SurfaceID     string         `json:"surfaceId"`
	CatalogID     string         `json:"catalogId,omitempty"`
	Components    []Component    `json:"components,omitempty"`
	DataModel     map[string]any `json:"dataModel,omitempty"`
	Metadata      map[string]any `json:"metadata,omitempty"`
	Theme         map[string]any `json:"theme,omitempty"`
	SendDataModel bool           `json:"sendDataModel,omitempty"`
}

// UpdateComponents defines or updates components on a surface.
type UpdateComponents struct {
	SurfaceID  string      `json:"surfaceId"`
	Components []Component `json:"components"`
	// Replace is a Pico extension for complete trees. Ordinary updates are
	// patches and may contain nodes that a later message will reference.
	Replace bool `json:"replace,omitempty"`
}

// UpdateDataModel replaces or deletes data at a JSON Pointer path on a surface.
// A value is mandatory. An explicit null deletes the selected path.
type UpdateDataModel struct {
	SurfaceID string `json:"surfaceId"`
	Path      string `json:"path,omitempty"`
	Value     any    `json:"value"`
}

func (u *UpdateDataModel) UnmarshalJSON(data []byte) error {
	var raw struct {
		SurfaceID string          `json:"surfaceId"`
		Path      string          `json:"path"`
		Value     json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if len(raw.Value) == 0 {
		return errors.New("updateDataModel.value is required, use null to delete")
	}
	u.SurfaceID, u.Path = raw.SurfaceID, raw.Path
	return json.Unmarshal(raw.Value, &u.Value)
}

// DeleteSurface removes an existing surface.
type DeleteSurface struct {
	SurfaceID string `json:"surfaceId"`
}

// Accessibility holds optional assistive-technology attributes on a component.
type Accessibility struct {
	Label       any    `json:"label,omitempty"`
	Description any    `json:"description,omitempty"`
	Hidden      any    `json:"hidden,omitempty"`
	Live        string `json:"live,omitempty"`
}

// Component is a flat component definition inside UpdateComponents.
// Common fields are lifted for convenience while all component-specific properties
// are retained in Props so unknown or catalog-extended fields round-trip cleanly.
type Component struct {
	ID            string         `json:"id"`
	Component     string         `json:"component"`
	Weight        *float64       `json:"weight,omitempty"`
	Accessibility *Accessibility `json:"@accessibility,omitempty"`
	Props         map[string]any `json:"-"`
}

// UnmarshalJSON decodes a flat A2UI component object into Component.
func (c *Component) UnmarshalJSON(data []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	decoded, err := ParseComponent(raw)
	if err == nil {
		*c = decoded
	}
	return err
}

// ParseComponent lifts common properties from a flat object. Both inline
// compilation and wire decoding use it without a JSON round trip.
func ParseComponent(raw map[string]any) (Component, error) {
	var c Component
	if raw == nil {
		return Component{}, errors.New("component must be a JSON object")
	}
	props := make(map[string]any, len(raw))
	for k, v := range raw {
		switch k {
		case "id":
			s, ok := v.(string)
			if !ok {
				return Component{}, fmt.Errorf("component.id must be a string")
			}
			c.ID = s
		case "component":
			s, ok := v.(string)
			if !ok {
				return Component{}, fmt.Errorf("component.component must be a string")
			}
			c.Component = s
		case "weight":
			if f, ok := toFloat64(v); ok {
				c.Weight = &f
			}
		case "@accessibility":
			if m, ok := v.(map[string]any); ok {
				live, _ := m["live"].(string)
				acc := &Accessibility{Label: m["label"], Description: m["description"], Hidden: m["hidden"], Live: live}
				c.Accessibility = acc
			}
		default:
			props[k] = v
		}
	}
	c.Props = props
	return c, nil
}

// MarshalJSON encodes Component back into a flat A2UI component object.
func (c Component) MarshalJSON() ([]byte, error) {
	out := make(map[string]any, len(c.Props)+4)
	for k, v := range c.Props {
		out[k] = v
	}
	out["id"] = c.ID
	out["component"] = c.Component
	if c.Weight != nil {
		out["weight"] = *c.Weight
	}
	if c.Accessibility != nil {
		out["@accessibility"] = c.Accessibility
	}
	return json.Marshal(out)
}

// Clone returns a deep copy of the component.
func (c Component) Clone() Component {
	out := Component{
		ID:        c.ID,
		Component: c.Component,
	}
	if c.Weight != nil {
		w := *c.Weight
		out.Weight = &w
	}
	out.Accessibility = c.Accessibility.clone()
	if c.Props != nil {
		out.Props = deepCloneMap(c.Props)
	}
	return out
}

func (a *Accessibility) clone() *Accessibility {
	if a == nil {
		return nil
	}
	return &Accessibility{
		Label:       deepClone(a.Label),
		Description: deepClone(a.Description),
		Hidden:      deepClone(a.Hidden),
		Live:        a.Live,
	}
}

// ChildTemplate dynamically generates child components from a data-model list.
type ChildTemplate struct {
	ComponentID string `json:"componentId"`
	Path        string `json:"path"`
}

// ChildList represents either a static list of component IDs or a template binding.
type ChildList struct {
	Static   []string
	Template *ChildTemplate
}

// ParseChildList extracts a ChildList from a component property value.
func ParseChildList(raw any) (ChildList, bool) {
	switch v := raw.(type) {
	case []any:
		ids := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				ids = append(ids, s)
			}
		}
		return ChildList{Static: ids}, true
	case []string:
		ids := make([]string, len(v))
		copy(ids, v)
		return ChildList{Static: ids}, true
	case map[string]any:
		cid, _ := v["componentId"].(string)
		path, _ := v["path"].(string)
		if cid != "" && path != "" {
			return ChildList{Template: &ChildTemplate{ComponentID: cid, Path: path}}, true
		}
	}
	return ChildList{}, false
}

// FunctionCall invokes a catalog function on the client.
type FunctionCall struct {
	Call       string         `json:"@call"`
	CatalogID  string         `json:"catalogId,omitempty"`
	Args       map[string]any `json:"args,omitempty"`
	ReturnType string         `json:"returnType,omitempty"`
}

// ParseFunctionCall parses a FunctionCall from a raw decoded JSON map.
func ParseFunctionCall(raw any) (*FunctionCall, bool) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, false
	}
	call, ok := m["@call"].(string)
	if !ok || call == "" {
		return nil, false
	}
	fc := &FunctionCall{Call: call}
	fc.CatalogID, _ = m["catalogId"].(string)
	if args, ok := m["args"].(map[string]any); ok {
		fc.Args = args
	}
	if rt, ok := m["returnType"].(string); ok {
		fc.ReturnType = rt
	}
	return fc, true
}

// EventAction dispatches a user action back to the agent/server.
type EventAction struct {
	UserMessage any            `json:"userMessage,omitempty"`
	Name        string         `json:"name"`
	Context     map[string]any `json:"context,omitempty"`
}

// Action is either a server EventAction or a local client FunctionCall.
type Action struct {
	Event        *EventAction  `json:"event,omitempty"`
	FunctionCall *FunctionCall `json:"functionCall,omitempty"`
}

// ParseAction parses a component's "action" property.
func ParseAction(raw any) (*Action, bool) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, false
	}
	if evRaw, ok := m["event"].(map[string]any); ok {
		name, _ := evRaw["name"].(string)
		if name != "" {
			ev := &EventAction{Name: name, UserMessage: evRaw["userMessage"]}
			if ctx, ok := evRaw["context"].(map[string]any); ok {
				ev.Context = ctx
			}
			return &Action{Event: ev}, true
		}
	}
	if fcRaw, ok := m["functionCall"]; ok {
		if fc, ok := ParseFunctionCall(fcRaw); ok {
			return &Action{FunctionCall: fc}, true
		}
	}
	return nil, false
}

// CheckRule is a single client-side validation rule.
type CheckRule struct {
	Condition any    `json:"condition"`
	Message   string `json:"message"`
}

// ParseChecks parses a component's "@checks" property.
func ParseChecks(raw any) []CheckRule {
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return nil
	}
	out := make([]CheckRule, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		msg, _ := m["message"].(string)
		if m["condition"] != nil {
			out = append(out, CheckRule{Condition: m["condition"], Message: msg})
		}
	}
	return out
}

// TabItem represents a single entry in Tabs.tabs.
type TabItem struct {
	Title any
	Child string
}

// ParseTabs parses Tabs.tabs from a component property.
func ParseTabs(raw any) []TabItem {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]TabItem, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		child, _ := m["child"].(string)
		if child != "" {
			out = append(out, TabItem{Title: m["title"], Child: child})
		}
	}
	return out
}

// ChoiceOption represents a single entry in ChoicePicker.options.
type ChoiceOption struct {
	Label any
	Value string
}

// ParseChoiceOptions parses ChoicePicker.options from a component property.
func ParseChoiceOptions(raw any) []ChoiceOption {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]ChoiceOption, 0, len(items))
	for _, item := range items {
		if value, ok := item.(string); ok && value != "" {
			out = append(out, ChoiceOption{Label: value, Value: value})
			continue
		}
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		val, _ := m["value"].(string)
		if val == "" {
			continue
		}
		label := m["label"]
		if label == nil {
			label = val
		}
		out = append(out, ChoiceOption{Label: label, Value: val})
	}
	return out
}

// ClientMessage is a client-to-server A2UI event message.
type ClientMessage struct {
	Version string        `json:"version"`
	Action  *ClientAction `json:"action,omitempty"`
	Error   *ClientError  `json:"error,omitempty"`
}

// ClientAction reports a user-initiated action from a component.
type ClientAction struct {
	UserMessage       string         `json:"userMessage,omitempty"`
	InstanceID        string         `json:"instanceId"`
	Revision          uint64         `json:"revision"`
	Name              string         `json:"name"`
	SurfaceID         string         `json:"surfaceId"`
	SourceComponentID string         `json:"sourceComponentId"`
	Timestamp         string         `json:"timestamp"`
	Context           map[string]any `json:"context"`
}

// ClientError reports a client-side validation or rendering error.
type ClientError struct {
	Code      string `json:"code"`
	SurfaceID string `json:"surfaceId"`
	Path      string `json:"path,omitempty"`
	Message   string `json:"message"`
}

// SurfaceID returns the target surface ID of the server message.
func (m ServerMessage) SurfaceID() string {
	switch {
	case m.CreateSurface != nil:
		return m.CreateSurface.SurfaceID
	case m.UpdateComponents != nil:
		return m.UpdateComponents.SurfaceID
	case m.UpdateDataModel != nil:
		return m.UpdateDataModel.SurfaceID
	case m.DeleteSurface != nil:
		return m.DeleteSurface.SurfaceID
	default:
		return ""
	}
}

// Kind returns the message kind name ("createSurface", "updateComponents",
// "updateDataModel", "deleteSurface", or "").
func (m ServerMessage) Kind() string {
	switch {
	case m.CreateSurface != nil:
		return "createSurface"
	case m.UpdateComponents != nil:
		return "updateComponents"
	case m.UpdateDataModel != nil:
		return "updateDataModel"
	case m.DeleteSurface != nil:
		return "deleteSurface"
	default:
		return ""
	}
}

// ParseValue accepts either a decoded JSON payload or its string form.
func ParseValue(value any) ([]ServerMessage, error) {
	if raw, ok := value.(string); ok {
		return ParseMessages([]byte(raw))
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return ParseMessages(raw)
}

// ParseMessages parses A2UI messages from either:
//   - a JSON array of message objects
//   - a single JSON message object
//   - JSON Lines (one JSON message object per non-empty line)
func ParseMessages(raw []byte) ([]ServerMessage, error) {
	if len(raw) > MaxBatchBytes {
		return nil, LimitError("batch bytes", len(raw), MaxBatchBytes)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("a2ui: empty payload")
	}
	switch trimmed[0] {
	case '[':
		var msgs []ServerMessage
		if err := json.Unmarshal(trimmed, &msgs); err != nil {
			return nil, fmt.Errorf("a2ui: invalid JSON array: %w", err)
		}
		if len(msgs) == 0 {
			return nil, errors.New("a2ui: message array is empty")
		}
		return msgs, nil
	case '{':
		// Decode one or more JSON objects (supports single object, JSONL, or pretty-printed stream).
		var msgs []ServerMessage
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		for {
			var msg ServerMessage
			err := dec.Decode(&msg)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("a2ui: invalid message[%d]: %w", len(msgs), err)
			}
			if len(msgs) >= MaxBatchMessages {
				return nil, LimitError("batch operations", len(msgs)+1, MaxBatchMessages)
			}
			msgs = append(msgs, msg)
		}
		if len(msgs) == 0 {
			return nil, errors.New("a2ui: no messages found")
		}
		return msgs, nil
	default:
		return nil, fmt.Errorf("a2ui: expected JSON object, array, or JSONL")
	}
}

// ValidateMessages validates a sequence of A2UI server messages.
func ValidateMessages(msgs []ServerMessage) error {
	if len(msgs) == 0 {
		return errors.New("a2ui: at least one message is required")
	}
	if len(msgs) > MaxBatchMessages {
		return LimitError("batch operations", len(msgs), MaxBatchMessages)
	}
	for i, msg := range msgs {
		if len(msg.SurfaceID()) > MaxIDBytes {
			return LimitError("surfaceId bytes", len(msg.SurfaceID()), MaxIDBytes)
		}
		if msg.SurfaceID() != strings.TrimSpace(msg.SurfaceID()) {
			return fmt.Errorf("message[%d]: invalid surfaceId", i)
		}
		if msg.Version == "" {
			return fmt.Errorf("message[%d]: missing version (expected %q)", i, Version)
		}
		if !SupportedVersion(msg.Version) {
			return fmt.Errorf("message[%d]: unsupported version %q (expected %q)", i, msg.Version, Version)
		}
		count := 0
		if msg.CreateSurface != nil {
			count++
		}
		if msg.UpdateComponents != nil {
			count++
		}
		if msg.UpdateDataModel != nil {
			count++
		}
		if msg.DeleteSurface != nil {
			count++
		}
		if count != 1 {
			return fmt.Errorf(
				"message[%d]: must set exactly one of createSurface, updateComponents, updateDataModel, deleteSurface",
				i,
			)
		}
		switch {
		case msg.CreateSurface != nil:
			if len(msg.CreateSurface.InstanceID) > MaxIDBytes {
				return LimitError("instanceId bytes", len(msg.CreateSurface.InstanceID), MaxIDBytes)
			}
			if strings.TrimSpace(msg.CreateSurface.SurfaceID) == "" {
				return fmt.Errorf("message[%d]: createSurface.surfaceId is required", i)
			}
			cs := msg.CreateSurface
			if cs.Theme != nil {
				return fmt.Errorf("message[%d]: theme is not supported in A2UI 1.0", i)
			}
			if cs.CatalogID != "" && !knownCatalog(cs.CatalogID) {
				return fmt.Errorf("message[%d]: unsupported 1.0 catalog %q", i, cs.CatalogID)
			}
			if err := checkValue(cs.Metadata, 0); err != nil {
				return err
			}
			if err := checkValue(cs.DataModel, 0); err != nil {
				return err
			}
			if err := checkSize("data model", cs.DataModel, MaxDataBytes); err != nil {
				return err
			}
			if cs.Components != nil {
				if err := validateComponents(cs.Components); err != nil {
					return fmt.Errorf("message[%d]: createSurface: %w", i, err)
				}
				if err := validateCatalogs(cs.Components, cs.CatalogID); err != nil {
					return fmt.Errorf("message[%d]: %w", i, err)
				}
			}
		case msg.UpdateComponents != nil:
			if strings.TrimSpace(msg.UpdateComponents.SurfaceID) == "" {
				return fmt.Errorf("message[%d]: updateComponents.surfaceId is required", i)
			}
			if err := validateComponents(msg.UpdateComponents.Components); err != nil {
				return fmt.Errorf("message[%d]: updateComponents: %w", i, err)
			}
			if msg.UpdateComponents.Replace &&
				!slices.ContainsFunc(
					msg.UpdateComponents.Components,
					func(c Component) bool { return c.ID == "root" },
				) {
				return fmt.Errorf("message[%d]: a replacement tree needs a root component", i)
			}
		case msg.UpdateDataModel != nil:
			if err := checkPointer(msg.UpdateDataModel.Path); err != nil {
				return err
			}
			if err := checkValue(msg.UpdateDataModel.Value, 0); err != nil {
				return err
			}
			if strings.TrimSpace(msg.UpdateDataModel.SurfaceID) == "" {
				return fmt.Errorf("message[%d]: updateDataModel.surfaceId is required", i)
			}
		case msg.DeleteSurface != nil:
			if strings.TrimSpace(msg.DeleteSurface.SurfaceID) == "" {
				return fmt.Errorf("message[%d]: deleteSurface.surfaceId is required", i)
			}
		}
	}
	// A gateway-assigned instance ID or a layout compiler can enlarge a
	// previously valid input. Bound the actual batch that both peers apply.
	return checkSize("batch", msgs, MaxBatchBytes)
}

func validateComponents(components []Component) error {
	if len(components) == 0 {
		return errors.New("components must not be empty")
	}
	if len(components) > MaxComponents {
		return LimitError("components", len(components), MaxComponents)
	}
	for j, comp := range components {
		if len(comp.ID) > MaxIDBytes {
			return LimitError("component ID bytes", len(comp.ID), MaxIDBytes)
		}
		if strings.TrimSpace(comp.ID) == "" || strings.TrimSpace(comp.Component) == "" {
			return fmt.Errorf("components[%d] requires id and component", j)
		}
		if err := checkValue(comp.Props, 0); err != nil {
			return err
		}
		if inspect := catalog[comp.Component].inspect; inspect != nil {
			static := Surface{Version: Version, CatalogID: PicoClawCatalogID}
			if _, err := inspect(&static, comp, "/", true); err != nil {
				return err
			}
		}
		if a := comp.Accessibility; a != nil {
			for _, v := range []any{a.Label, a.Description, a.Hidden} {
				if err := checkValue(v, 0); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func deepClone(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return deepCloneMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = deepClone(item)
		}
		return out
	case []string:
		out := make([]string, len(x))
		copy(out, x)
		return out
	case []float64:
		out := make([]float64, len(x))
		copy(out, x)
		return out
	default:
		return v
	}
}

func deepCloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = deepClone(v)
	}
	return out
}
