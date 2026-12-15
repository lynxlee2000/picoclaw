package a2ui

import (
	"encoding/json"
	"strings"
)

// DataEditor is the single writer of a local surface draft for one revision.
// Construct a new editor when the server replaces the model or components.
type DataEditor struct {
	surface   *Surface
	fixedTree bool
	dataBytes int
}

func NewDataEditor(surface *Surface) *DataEditor {
	// Local editors can reuse the authoritative traversal. A standalone
	// surface may not have been through Snapshot.Apply yet.
	plan := surface.plan
	if plan == nil {
		copySurface := *surface
		if copySurface.prepare() == nil {
			plan = copySurface.plan
		}
	}
	return &DataEditor{surface: surface, fixedTree: plan != nil && !plan.dataDependent}
}

// SetData avoids walking a static form and re-encoding all other fields on
// each keystroke. For an existing binding only the edited JSON value changes
// size; insertion and array growth still need the full data-model check.
func (e *DataEditor) SetData(path string, value any) error {
	s := e.surface
	if !e.fixedTree || strings.TrimSpace(path) == "" {
		return s.SetData(path, value)
	}
	if err := checkPointer(path); err != nil {
		return err
	}
	previous, exists := GetPointer(s.Data, path)
	if !exists {
		data, err := setPointer(s.Data, path, value)
		if err != nil {
			return err
		}
		s.Data, e.dataBytes = data, 0
		return nil
	}
	tokens := pointerTokens(path)
	if err := checkValue(value, len(tokens)); err != nil {
		return err
	}
	if e.dataBytes == 0 {
		data, err := json.Marshal(s.Data)
		if err != nil {
			return err
		}
		e.dataBytes = len(data)
	}
	old, err := json.Marshal(previous)
	if err != nil {
		return err
	}
	next, err := json.Marshal(value)
	if err != nil {
		return err
	}
	size := e.dataBytes - len(old) + len(next)
	if size > MaxDataBytes {
		return LimitError("data model bytes", size, MaxDataBytes)
	}
	data, err := setPointerTokens(s.Data, tokens, value)
	if err != nil {
		return err
	}
	s.Data, e.dataBytes = data, size
	return nil
}
