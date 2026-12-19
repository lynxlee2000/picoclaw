// Package a2ui translates flat surface messages at the transport boundary.
package a2ui

import (
	"encoding/json"
	"errors"
)

type Message map[string]any
type object = map[string]any

var invalid = errors.New("invalid A2UI surface")

func str(v any) string                     { s, _ := v.(string); return s }
func obj(v any) object                     { m, _ := v.(object); return m }
func list(v any) []any                     { a, _ := v.([]any); return a }
func message(key string, v object) Message { return Message{"version": "v1.0", key: v} }
func messages(raw []byte) ([]Message, error) {
	var a []Message
	if json.Unmarshal(raw, &a) != nil {
		var m Message
		if json.Unmarshal(raw, &m) != nil {
			return nil, invalid
		}
		if v, ok := m["messages"]; ok {
			b, _ := json.Marshal(v)
			if json.Unmarshal(b, &a) != nil {
				return nil, invalid
			}
		} else {
			a = []Message{m}
		}
	}
	if len(a) == 0 {
		return nil, invalid
	}
	return a, nil
}
