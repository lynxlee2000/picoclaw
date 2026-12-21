package protocol

import (
	"encoding/json"
	"errors"
)

// Control packets belong to the WebSocket session, not to an AG-UI run.
// Only these packets use a request ID and a nested payload.
type controlPacket StreamFrame

func (f StreamFrame) IsEvent() bool {
	return len(f.Type) > 0 && f.Type[0] >= 'A' && f.Type[0] <= 'Z'
}

// MarshalJSON writes one flat AG-UI event. Payload is an internal, typed body
// used by the capability projector, never a second envelope on the wire.
// Routing keys live in metadata so a generic client can consume events without
// knowing about the session multiplexing used by Pico.
func (f StreamFrame) MarshalJSON() ([]byte, error) {
	if f.Type == FrameRun {
		if f.Run == nil {
			return nil, errors.New("missing RunAgentInput")
		}
		return json.Marshal(f.Run)
	}
	if !f.IsEvent() {
		return json.Marshal(controlPacket(f))
	}
	if f.SessionOnly {
		f.SessionOnly = false
		return json.Marshal(struct {
			Type  string      `json:"type"`
			Event StreamFrame `json:"event"`
		}{FrameSessionUpdate, f})
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(f.Payload, &body); err != nil {
		return nil, err
	}
	if body == nil {
		return nil, errors.New("AG-UI event body must be an object")
	}
	body["type"], _ = json.Marshal(f.Type)
	if f.Timestamp != 0 {
		body["timestamp"], _ = json.Marshal(f.Timestamp)
	}
	if f.SessionID != "" || f.TurnID != "" {
		meta := make(map[string]json.RawMessage)
		if raw, ok := body["metadata"]; ok {
			if err := json.Unmarshal(raw, &meta); err != nil || meta == nil {
				return nil, errors.New("AG-UI metadata must be an object")
			}
		}
		if f.SessionID != "" {
			meta["sessionId"], _ = json.Marshal(f.SessionID)
		}
		if f.TurnID != "" {
			meta["turnId"], _ = json.Marshal(f.TurnID)
		}
		body["metadata"], _ = json.Marshal(meta)
	}
	return json.Marshal(body)
}

func (f *StreamFrame) UnmarshalJSON(data []byte) error {
	var header struct {
		Type      string `json:"type"`
		Timestamp int64  `json:"timestamp"`
		Metadata  struct {
			SessionID string `json:"sessionId"`
			TurnID    string `json:"turnId"`
		} `json:"metadata"`
		ThreadID string          `json:"threadId"`
		RunID    string          `json:"runId"`
		Payload  json.RawMessage `json:"payload"`
		Event    json.RawMessage `json:"event"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		return err
	}
	if header.Type == FrameSessionUpdate {
		// The multiplexed socket also carries unsolicited deliveries (for
		// example card state at subscription). Do not recursively unwrap
		// arbitrary controls or let a session update inject run boundaries.
		var inner struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(header.Event, &inner); err != nil {
			return err
		}
		switch inner.Type {
		case EventRunStarted, EventRunFinished, EventRunError:
			return errors.New("session update cannot carry a run boundary")
		}
		if !(StreamFrame{Type: inner.Type}).IsEvent() {
			return errors.New("expected a session event")
		}
		if err := f.UnmarshalJSON(header.Event); err != nil {
			return err
		}
		f.SessionOnly = true
		return nil
	}
	if header.Type == "" {
		var input RunAgentInput
		if err := json.Unmarshal(data, &input); err != nil {
			return err
		}
		if input.ThreadID == "" || input.RunID == "" || len(input.Messages) == 0 {
			return errors.New("incomplete RunAgentInput")
		}
		*f = input.Frame()
		return nil
	}
	if header.Type == FrameRun {
		return errors.New("RunAgentInput must not be enveloped")
	}
	*f = StreamFrame{Type: header.Type, Timestamp: header.Timestamp}
	if !f.IsEvent() {
		return json.Unmarshal(data, (*controlPacket)(f))
	}
	if header.Payload != nil {
		return errors.New("AG-UI execution events must be flat")
	}
	f.SessionID, f.TurnID = header.Metadata.SessionID, header.Metadata.TurnID
	if f.Type == EventRunStarted || f.Type == EventRunFinished {
		f.SessionID = header.ThreadID
		if f.TurnID == "" {
			f.TurnID = header.RunID
		}
	}
	// Keep raw event fields until the receiving branch knows the body type.
	// In particular, do not decode large GenUI documents as interface{}.
	f.Payload = append(json.RawMessage(nil), data...)
	return nil
}
