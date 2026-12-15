package a2ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// The frame limit only bounds the input on the wire. These limits also bound
// state accumulated across updates and the work to expand a single card.
const (
	MaxComponents    = 512
	MaxRenderDepth   = 32
	MaxRenderNodes   = 2048
	MaxDataBytes     = 1 << 20
	MaxArrayLength   = 4096
	MaxSurfaces      = 64
	MaxBatchMessages = 128
	MaxBatchBytes    = 2 << 20
	MaxSnapshotBytes = 8 << 20
	MaxIDBytes       = 256
	maxValueDepth    = 64
	maxPathBytes     = 4096
)

var (
	ErrLimit      = errors.New("a2ui: resource limit exceeded")
	errArrayIndex = fmt.Errorf("%w: array index must be between 0 and %d", ErrLimit, MaxArrayLength-1)
)

// LimitError preserves errors.Is(err, ErrLimit) and tells the caller what to shrink.
func LimitError(resource string, got, limit int) error {
	return fmt.Errorf("%w: %s = %d (maximum %d)", ErrLimit, resource, got, limit)
}

func checkPointer(path string) error {
	if len(path) > maxPathBytes {
		return LimitError("binding path bytes", len(path), maxPathBytes)
	}
	if n := strings.Count(path, "/"); n > maxValueDepth {
		return LimitError("binding path depth", n, maxValueDepth)
	}
	return nil
}

func checkValue(v any, depth int) error {
	if depth > maxValueDepth {
		return LimitError("value depth", depth, maxValueDepth)
	}
	switch value := v.(type) {
	case []any:
		if len(value) > MaxArrayLength {
			return LimitError("array items", len(value), MaxArrayLength)
		}
		for _, child := range value {
			if err := checkValue(child, depth+1); err != nil {
				return err
			}
		}
	case map[string]any:
		if len(value) > MaxArrayLength {
			return LimitError("object fields", len(value), MaxArrayLength)
		}
		for _, child := range value {
			if err := checkValue(child, depth+1); err != nil {
				return err
			}
		}
	case []string, []float64:
		if n := arrayLength(value); n > MaxArrayLength {
			return LimitError("array items", n, MaxArrayLength)
		}
	case string:
		if len(value) > MaxDataBytes {
			return LimitError("string bytes", len(value), MaxDataBytes)
		}
	}
	return nil
}

func checkSize(name string, v any, limit int) error {
	encoded, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(encoded) > limit {
		return LimitError(name+" bytes", len(encoded), limit)
	}
	return nil
}

type eventKey struct{ component, name string }

type renderPlan struct {
	dataDependent bool
	actions       map[eventKey][]eventFields
}

// prepare derives a reachability index and edit policy in the same bounded
// traversal that validates a revision. Never modify a published plan.
func (s *Surface) prepare() error {
	plan := &renderPlan{actions: make(map[eventKey][]eventFields)}
	if err := s.walk(nil, plan); err != nil {
		return err
	}
	s.plan = plan
	return nil
}

func (s *Surface) ValidateRender() error { return s.walk(nil, nil) }

// Walk visits all reachable components, including hidden tabs and templates.
func (s *Surface) Walk(onVisit func(Component, string)) error { return s.walk(onVisit, nil) }

func (s *Surface) walk(onVisit func(Component, string), plan *renderPlan) error {
	remaining := MaxRenderNodes
	var visit func(id, scope string, depth int) error
	visit = func(id, scope string, depth int) error {
		remaining--
		if depth >= MaxRenderDepth {
			return LimitError("component depth", depth+1, MaxRenderDepth)
		}
		if remaining < 0 {
			return LimitError("expanded render nodes", MaxRenderNodes-remaining, MaxRenderNodes)
		}
		if len(scope) > maxPathBytes {
			return LimitError("template scope bytes", len(scope), maxPathBytes)
		}
		component, ok := s.Components[id]
		if !ok {
			// Referenced components may arrive in a later batch.
			return nil
		}
		if onVisit != nil {
			onVisit(component, scope)
		}
		spec := catalog[component.Component]
		props := component.Props
		if inspect := spec.inspect; inspect != nil {
			info, err := inspect(s, component, scope, false)
			remaining -= info.cost
			if remaining < 0 {
				item := "expanded render nodes including " + component.Component
				if info.units != "" {
					item += " (" + info.units + ")"
				}
				return LimitError(item, MaxRenderNodes-remaining, MaxRenderNodes)
			}
			if err != nil {
				return err
			}
			if plan != nil {
				plan.dataDependent = plan.dataDependent || spec.dataDependent
				if len(info.events) > 0 {
					if act, ok := ParseAction(props["action"]); ok && act.Event != nil {
						key := eventKey{component.ID, act.Event.Name}
						plan.actions[key] = append(plan.actions[key], info.events...)
					}
				}
			}
		}
		switch spec.slots {
		case TabChildren:
			for _, tab := range ParseTabs(props["tabs"]) {
				if err := visit(tab.Child, scope, depth+1); err != nil {
					return err
				}
			}
		case ModalChildren:
			for _, key := range []string{"trigger", "content"} {
				if child, _ := props[key].(string); child != "" {
					if err := visit(child, scope, depth+1); err != nil {
						return err
					}
				}
			}
		case SingleChild:
			if id, _ := props["child"].(string); id != "" {
				return visit(id, scope, depth+1)
			}
		case MultipleChildren:
			if list, ok := ParseChildList(props["children"]); ok {
				if plan != nil && list.Template != nil {
					plan.dataDependent = true
				}
				for child, childScope := range s.Children(list, scope) {
					if err := visit(child, childScope, depth+1); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	return visit(s.RootID(), "/", 0)
}

func arrayLength(value any) int {
	switch items := value.(type) {
	case []any:
		return len(items)
	case []float64:
		return len(items)
	case []string:
		return len(items)
	default:
		return 0
	}
}
