package a2ui

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Surface holds the live component tree and data model for a single A2UI surface.
type Surface struct {
	plan          *renderPlan          // immutable per validated revision, never serialized
	Version       string               `json:"version"`
	Metadata      map[string]any       `json:"metadata,omitempty"`
	ID            string               `json:"surfaceId"`
	InstanceID    string               `json:"instanceId"`
	CatalogID     string               `json:"catalogId"`
	SendDataModel bool                 `json:"sendDataModel,omitempty"`
	Components    map[string]Component `json:"components"`
	Order         []string             `json:"order"`
	Data          any                  `json:"data"`
	Deleted       bool                 `json:"-"`
	Revision      uint64               `json:"revision"`
}

// NewSurface creates an empty Surface for the given surfaceId and catalogId.
func NewSurface(surfaceID, catalogID string) *Surface {
	if catalogID == "" {
		catalogID = BasicCatalogID
	}
	return &Surface{
		Version:    Version,
		ID:         surfaceID,
		InstanceID: rand.Text(),
		CatalogID:  catalogID,
		Components: make(map[string]Component),
		Data:       map[string]any{},
	}
}

// Apply applies one validated message. Snapshot.Apply validates the whole batch
// first and only publishes after checking the expanded tree.
func (s *Surface) Apply(msg ServerMessage) error {
	if err := ValidateMessages([]ServerMessage{msg}); err != nil {
		return err
	}
	return s.applyValidated(msg)
}

func (s *Surface) applyValidated(msg ServerMessage) error {
	if cs := msg.CreateSurface; cs != nil {
		if s.Revision != 0 && !s.Deleted && s.ID == cs.SurfaceID {
			return fmt.Errorf("a2ui: surface %q already exists", cs.SurfaceID)
		}
		next := Surface{
			Version: msg.Version, ID: cs.SurfaceID, CatalogID: cs.CatalogID,
			InstanceID: cs.InstanceID, SendDataModel: cs.SendDataModel,
			Metadata:   deepCloneMap(cs.Metadata),
			Components: make(map[string]Component, len(cs.Components)),
			Data:       map[string]any{}, Revision: s.Revision + 1,
		}
		if next.InstanceID == "" {
			next.InstanceID = rand.Text()
		}
		if cs.DataModel != nil {
			next.Data = deepCloneMap(cs.DataModel)
		}
		next.putComponents(cs.Components)
		*s = next
		return nil
	}
	if s.ID != "" && msg.SurfaceID() != s.ID {
		return fmt.Errorf("a2ui: surfaceId mismatch: got %q, want %q", msg.SurfaceID(), s.ID)
	}
	if s.Version != "" && msg.Version != s.Version {
		return fmt.Errorf("a2ui: surface %q is %s, got %s", s.ID, s.Version, msg.Version)
	}
	switch {
	case msg.UpdateComponents != nil:
		components := msg.UpdateComponents.Components
		if err := validateCatalogs(components, s.CatalogID); err != nil {
			return err
		}
		if msg.UpdateComponents.Replace {
			s.Components = nil
			s.Order = nil
		} else if len(s.Components)+len(components) > MaxComponents {
			ids := make(map[string]bool, len(components))
			for _, comp := range components {
				if _, exists := s.Components[comp.ID]; !exists {
					ids[comp.ID] = true
				}
			}
			if size := len(s.Components) + len(ids); size > MaxComponents {
				return LimitError("components on surface", size, MaxComponents)
			}
		}
		if s.Components == nil {
			s.Components = make(map[string]Component, len(components))
		}
		s.putComponents(components)
	case msg.UpdateDataModel != nil:
		ud := msg.UpdateDataModel
		if ud.Value == nil {
			s.Data = DeletePointer(s.Data, ud.Path)
		} else {
			data, err := setPointer(s.Data, ud.Path, ud.Value)
			if err != nil {
				return err
			}
			s.Data = data
		}
	case msg.DeleteSurface != nil:
		s.Deleted = true
	}
	s.plan = nil
	s.Version, s.ID = msg.Version, msg.SurfaceID()
	s.Revision++
	return nil
}

func (s *Surface) putComponents(components []Component) {
	for _, comp := range components {
		if _, exists := s.Components[comp.ID]; !exists {
			s.Order = append(s.Order, comp.ID)
		}
		s.Components[comp.ID] = comp.Clone()
	}
}

// RootID waits for the root definition in a streamed tree.
func (s *Surface) RootID() string {
	if s != nil {
		if _, ok := s.Components["root"]; ok {
			return "root"
		}
	}
	return ""
}

// Clone returns a deep copy of the surface safe to share across goroutines.
func (s *Surface) Clone() *Surface {
	if s == nil {
		return nil
	}
	out := &Surface{
		Version: s.Version, Metadata: deepCloneMap(s.Metadata),
		ID:            s.ID,
		InstanceID:    s.InstanceID,
		CatalogID:     s.CatalogID,
		SendDataModel: s.SendDataModel,
		Components:    make(map[string]Component, len(s.Components)),
		Order:         append([]string(nil), s.Order...),
		Data:          deepClone(s.Data),
		Deleted:       s.Deleted,
		Revision:      s.Revision,
	}
	for k, v := range s.Components {
		out.Components[k] = v.Clone()
	}
	return out
}

// Children resolves static references and list templates in display order.
// Validation and rendering must traverse identical scopes.
func (s *Surface) Children(list ChildList, scope string) iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		if list.Template == nil {
			for _, id := range list.Static {
				if !yield(id, scope) {
					return
				}
			}
			return
		}
		base := ResolvePath(scope, list.Template.Path)
		raw, _ := GetPointer(s.Data, base)
		switch items := raw.(type) {
		case []any:
			for i := range items {
				if !yield(list.Template.ComponentID, JoinPointer(base, strconv.Itoa(i))) {
					return
				}
			}
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(items)) {
				if !yield(list.Template.ComponentID, JoinPointer(base, k)) {
					return
				}
			}
		}
	}
}

// BindingPath accepts a single @path. An ordinary path key is literal data.
func (s *Surface) BindingPath(raw any, scope string) (string, bool) {
	m, ok := raw.(map[string]any)
	if !ok || len(m) != 1 {
		return "", false
	}
	p, ok := m["@path"].(string)
	if !ok {
		return "", false
	}
	return ResolvePath(scope, p), true
}

// ResolveValue resolves a DynamicValue (literal, DataBinding, or FunctionCall)
// against the surface's Data model at scope.
func (s *Surface) ResolveValue(raw any, scope string) any {
	eval := evaluation{surface: s, remaining: MaxRenderNodes}
	return eval.resolve(raw, scope, 0)
}

func (e *evaluation) resolve(raw any, scope string, depth int) any {
	if raw == nil || depth >= MaxRenderDepth || e.remaining == 0 {
		return nil
	}
	e.remaining--
	if path, ok := e.surface.BindingPath(raw, scope); ok {
		if e.surface == nil {
			return nil
		}
		v, _ := GetPointer(e.surface.Data, path)
		return v
	}
	if obj, ok := raw.(map[string]any); ok && e.surface != nil {
		if _, exists := obj["@call"]; exists {
			if fc, ok := ParseFunctionCall(raw); ok {
				return e.call(fc, scope, depth)
			}
			return nil
		}
	}
	return raw
}

// ResolveString resolves a DynamicString property.
func (s *Surface) ResolveString(raw any, scope string) string {
	return valueToString(s.ResolveValue(raw, scope))
}

// ResolveNumber resolves a DynamicNumber property.
func (s *Surface) ResolveNumber(raw any, scope string) (float64, bool) {
	v := s.ResolveValue(raw, scope)
	if f, ok := toFloat64(v); ok {
		return f, true
	}
	return 0, false
}

// ResolveBool resolves a DynamicBoolean property.
func (s *Surface) ResolveBool(raw any, scope string) bool {
	return s.valueToBool(s.ResolveValue(raw, scope))
}

// ResolveStringList resolves a DynamicStringList property.
func (s *Surface) ResolveStringList(raw any, scope string) []string {
	v := s.ResolveValue(raw, scope)
	switch x := v.(type) {
	case []string:
		out := make([]string, len(x))
		copy(out, x)
		return out
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if str := valueToString(item); str != "" {
				out = append(out, str)
			}
		}
		return out
	case string:
		if x != "" {
			return []string{x}
		}
	}
	return nil
}

// SetData updates a value at the given JSON Pointer path in the surface's data model.
func (s *Surface) SetData(path string, val any) error {
	if s == nil || strings.TrimSpace(path) == "" {
		return fmt.Errorf("a2ui: missing binding path")
	}
	data, err := setPointer(s.Data, path, val)
	if err != nil {
		return err
	}
	next := *s
	next.Data = data
	if err := next.prepare(); err != nil {
		return err
	}
	s.Data, s.plan = data, next.plan
	return nil
}

// EvaluateChecks runs a list of CheckRules at scope and returns all failed messages.
func (s *Surface) EvaluateChecks(checks []CheckRule, scope string) []string {
	var errs []string
	for _, rule := range checks {
		result := s.ResolveValue(rule.Condition, scope)
		if !s.valueToBool(result) {
			msg := strings.TrimSpace(rule.Message)
			if obj, ok := result.(map[string]any); ok {
				if reason, _ := obj["message"].(string); strings.TrimSpace(reason) != "" {
					msg = reason
				}
			}
			if msg == "" {
				msg = "Invalid value"
			}
			errs = append(errs, msg)
		}
	}
	return errs
}

// WithTableRow attaches the original (unsorted) row to an event. Treat row
// objects as literal data, even when a cell or key looks like a binding.
func (ev EventAction) WithTableRow(index int, row any) *EventAction {
	values := make(map[string]any, len(ev.Context)+2)
	maps.Copy(values, ev.Context)
	values["rowIndex"] = index
	values["row"] = tableRowValue{row}
	ev.Context = values
	return &ev
}

type tableRowValue struct{ data any }

// BuildAction responds in the version that created the surface,
// resolving every DynamicValue in ev.Context against the current Data model.
func (s *Surface) BuildAction(sourceComponentID string, ev *EventAction, scope string) ClientMessage {
	ctx := make(map[string]any, len(ev.Context))
	userMessage := ""
	if ev.UserMessage != nil {
		userMessage = s.ResolveString(ev.UserMessage, scope)
	}
	remaining := MaxDataBytes - len(userMessage)
	for k, v := range ev.Context {
		var value any
		if row, ok := v.(tableRowValue); ok {
			value = row.data
		} else {
			value = s.ResolveValue(v, scope)
		}
		// Several context keys can reference the same large model subtree.
		encoded, err := json.Marshal(value)
		remaining -= len(k) + len(encoded)
		if err != nil || remaining < 0 {
			return ClientMessage{
				Version: s.Version,
				Error:   &ClientError{Code: "action_too_large", SurfaceID: s.ID, Message: ErrLimit.Error()},
			}
		}
		ctx[k] = deepClone(value)
	}
	return ClientMessage{
		Version: s.Version,
		Action: &ClientAction{
			UserMessage:       userMessage,
			Name:              ev.Name,
			InstanceID:        s.InstanceID,
			Revision:          s.Revision,
			SurfaceID:         s.ID,
			SourceComponentID: sourceComponentID,
			Timestamp:         time.Now().UTC().Format(time.RFC3339),
			Context:           ctx,
		},
	}
}
