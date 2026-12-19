package a2ui

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/sipeed/picoclaw/pkg/genui"
)

// Standard clients echo action context even when they ignore surface extensions.
const identityKey = "_picoclawSurfaceRevision"

type action struct {
	ID       string `json:"surfaceId"`
	Instance string `json:"instanceId"`
	Revision uint64 `json:"revision"`
	Name     string `json:"actionName"`
	Context  object `json:"context,omitempty"`
}

func DecodeUserAction(raw []byte) (genui.ClientEvent, error) {
	var w struct {
		UserAction struct {
			action
			StandardName string `json:"name"`
		} `json:"userAction"`
	}
	if len(raw) > genui.MaxActionPayloadBytes+4096 || json.Unmarshal(raw, &w) != nil {
		return genui.ClientEvent{}, invalid
	}
	a := w.UserAction
	if a.Name == "" {
		a.Name = a.StandardName
	}
	if raw, ok := a.Context[identityKey]; ok {
		rev, instance, found := strings.Cut(str(raw), ":")
		revision, err := strconv.ParseUint(rev, 10, 64)
		if !found || err != nil || revision == 0 || instance == "" || (a.Instance != "" && a.Instance != instance) || (a.Revision != 0 && a.Revision != revision) {
			return genui.ClientEvent{}, invalid
		}
		a.Instance, a.Revision = instance, revision
		delete(a.Context, identityKey)
	}
	if a.ID == "" || a.Name == "" || (a.Instance == "") != (a.Revision == 0) {
		return genui.ClientEvent{}, invalid
	}
	return genui.ClientEvent{Kind: genui.KindCard, ID: a.ID, InstanceID: a.Instance, Revision: a.Revision, Name: a.Name, Payload: a.Context}, nil
}
func EncodeUserAction(e genui.ClientEvent) ([]byte, error) {
	return json.Marshal(Message{"version": "v1.0", "userAction": action{e.ID, e.InstanceID, e.Revision, e.Name, e.Payload}})
}

// DecodeUserActionForSnapshot resolves standard surface-only actions against
// the caller's session snapshot. Never refresh a supplied stale identity.
func DecodeUserActionForSnapshot(raw []byte, s genui.Snapshot) (genui.ClientEvent, error) {
	ev, err := DecodeUserAction(raw)
	if err != nil {
		return genui.ClientEvent{}, err
	}
	if ev.InstanceID == "" {
		for _, i := range s.Items {
			if i.ID == ev.ID && i.Card != nil {
				ev.InstanceID = i.InstanceID
				ev.Revision = i.Revision
				break
			}
		}
	}
	if err := s.CheckEvent(ev); err != nil {
		return genui.ClientEvent{}, err
	}
	return ev, nil
}
