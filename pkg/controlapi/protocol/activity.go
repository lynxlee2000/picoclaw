package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// NewActivityFrame sends a new document as a snapshot. For the two mutable
// Pico activities (approval and feedback), an update sets named fields on an
// existing document. RFC 6902 add replaces an existing object member, and
// unlike replace also allows a new field such as the decision notice.
func NewActivityFrame(frameType, sessionID, turnID, messageID, activityType string, content any) (StreamFrame, error) {
	if messageID == "" || activityType == "" {
		return StreamFrame{}, errors.New("activity requires an identity and type")
	}
	raw, err := json.Marshal(content)
	if err != nil {
		return StreamFrame{}, err
	}
	if len(raw) == 0 || raw[0] != '{' {
		return StreamFrame{}, errors.New("activity content must be an object")
	}
	switch frameType {
	case EventActivitySnapshot:
		return NewStreamFrame(frameType, sessionID, turnID, ActivitySnapshotPayload{
			MessageID: messageID, ActivityType: activityType, Content: raw, Replace: true,
		})
	case EventActivityDelta:
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return StreamFrame{}, err
		}
		ops := make([]PatchOperation, 0, len(fields))
		for name, value := range fields {
			path := "/" + strings.ReplaceAll(strings.ReplaceAll(name, "~", "~0"), "/", "~1")
			ops = append(ops, PatchOperation{Op: "add", Path: path, Value: value})
		}
		slices.SortFunc(ops, func(a, b PatchOperation) int { return strings.Compare(a.Path, b.Path) })
		return NewStreamFrame(
			frameType,
			sessionID,
			turnID,
			ActivityDeltaPayload{MessageID: messageID, ActivityType: activityType, Patch: ops},
		)
	default:
		return StreamFrame{}, fmt.Errorf("invalid activity type %q", frameType)
	}
}

// ActivityUpdate extracts the changed fields for Pico's typed state reducers.
// A delta only describes changes. Never interpret an unsupported patch as a
// full document or forward it to a text-only peer.
func ActivityUpdate(f StreamFrame) (ActivitySnapshotPayload, error) {
	if f.Type == EventActivitySnapshot {
		return DecodePayload[ActivitySnapshotPayload](f)
	}
	if f.Type != EventActivityDelta {
		return ActivitySnapshotPayload{}, errors.New("expected an activity event")
	}
	d, err := DecodePayload[ActivityDeltaPayload](f)
	if err != nil {
		return ActivitySnapshotPayload{}, err
	}
	fields := make(map[string]json.RawMessage, len(d.Patch))
	for _, op := range d.Patch {
		key, ok := strings.CutPrefix(op.Path, "/")
		if !ok || strings.Contains(key, "/") || (op.Op != "add" && op.Op != "replace") || len(op.Value) == 0 {
			return ActivitySnapshotPayload{}, errors.New("invalid activity field update")
		}
		key = strings.ReplaceAll(strings.ReplaceAll(key, "~1", "/"), "~0", "~")
		fields[key] = op.Value
	}
	content, err := json.Marshal(fields)
	return ActivitySnapshotPayload{MessageID: d.MessageID, ActivityType: d.ActivityType, Content: content}, err
}
