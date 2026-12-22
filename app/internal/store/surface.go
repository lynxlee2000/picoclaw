package store

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

var ErrStaleAction = errors.New("surface changed")
var errCardsUnavailable = errors.New("could not load interactive surface")

type surfaceIndex map[string]*a2ui.Surface

func (chat *conversation) finishCardRequest(id string) {
	for key, req := range chat.cardRequests {
		if req == id {
			delete(chat.cardRequests, key)
		}
	}
}
func streamActivity(f protocol.StreamFrame) protocol.ActivitySnapshotPayload {
	if f.Type != protocol.EventActivitySnapshot && f.Type != protocol.EventActivityDelta {
		return protocol.ActivitySnapshotPayload{}
	}
	p, _ := protocol.ActivityUpdate(f)
	return p
}

type surfaceChange struct {
	id      string
	item    *a2ui.Surface
	pending []string
	err     error
}

func projectSurface(id string, p protocol.A2UISurfaceContent) surfaceChange {
	invalid := surfaceChange{err: errCardsUnavailable}
	if id == "" || len(p.Operations) == 0 {
		return invalid
	}
	var d struct {
		Version string
		Delete  *struct {
			ID string `json:"surfaceId"`
		} `json:"deleteSurface"`
	}
	if json.Unmarshal(p.Operations[0], &d) != nil || d.Version != "1.0" {
		return invalid
	}
	if d.Delete != nil {
		if len(p.Operations) != 1 || d.Delete.ID != id {
			return invalid
		}
		return surfaceChange{id: id}
	}
	if p.Revision == "" {
		return invalid
	}
	surface, e := a2ui.DecodeSurface(p.Operations)
	if e != nil || surface.SurfaceID != id {
		return invalid
	}
	surface.Revision = p.Revision
	surface.Fallback = p.Fallback
	// Versions are for inspection only. Never restore an app from an older checkpoint.
	budget := 256 << 10
	for _, v := range p.Versions {
		if len(surface.Versions) >= 4 {
			break
		}
		for _, m := range v.Messages {
			budget -= len(m)
		}
		if budget < 0 {
			break
		}
		old, err := a2ui.DecodeSurface(v.Messages)
		if err != nil || old.SurfaceID != id || v.Revision == "" || v.Revision == p.Revision {
			continue
		}
		if slices.Contains(old.CatalogIDs(), a2ui.MCPCatalog) {
			continue
		}
		surface.Versions = append(surface.Versions, a2ui.Version{Revision: v.Revision, Messages: old.Messages})
	}
	return surfaceChange{id: id, item: &surface, pending: p.PendingActions}
}
func decodeActivity(a protocol.ActivitySnapshotPayload) surfaceChange {
	var p protocol.A2UISurfaceContent
	if json.Unmarshal(a.Content, &p) != nil || !strings.HasPrefix(a.MessageID, "surface:") {
		return surfaceChange{err: errCardsUnavailable}
	}
	return projectSurface(strings.TrimPrefix(a.MessageID, "surface:"), p)
}
func (chat *conversation) commitSurface(change surfaceChange, turn string, created time.Time) bool {
	if change.err != nil {
		chat.cardError = change.err
		return true
	}
	id := change.id
	prior := chat.surfaces[id]
	if change.item != nil && prior != nil && prior.Revision == change.item.Revision {
		return false
	}
	if prior == nil && change.item != nil && len(chat.surfaces) >= a2ui.MaxSurfaces {
		chat.cardError = errCardsUnavailable
		return true
	}
	chat.surfaces = maps.Clone(chat.surfaces)
	if chat.surfaces == nil {
		chat.surfaces = make(surfaceIndex)
	}
	chat.surfaceChanges++
	chat.cardError = nil
	delete(chat.cardRequests, id)
	if change.item == nil {
		delete(chat.surfaces, id)
		chat.removeMessage(a2ui.MessageID(id))
		if chat.stageID == id {
			chat.stageID = ""
		}
		return true
	}
	if len(change.pending) > 0 {
		if chat.cardRequests == nil {
			chat.cardRequests = map[string]string{}
		}
		chat.cardRequests[id] = change.pending[0]
	}
	chat.surfaces[id] = change.item
	if chat.index(a2ui.MessageID(id)) < 0 {
		row := surfaceRow(id, change.item.Fallback, created)
		row.TurnID = turn
		chat.addMessage(row)
	}
	return true
}
func (s *AppStore) OpenStage(id string) {
	s.mu.Lock()
	if chat := s.chat; chat != nil && (id == "" || chat.surfaces[id] != nil) {
		chat.stageID = id
	}
	s.mu.Unlock()
	s.notify()
}
func (s *AppStore) StageItem() *a2ui.Surface {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chat == nil {
		return nil
	}
	return s.chat.surfaces[s.chat.stageID]
}

func (s *AppStore) StageMediaReader(item *a2ui.Surface) func(context.Context, string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chat == nil || s.chat.gateway == nil || s.chat.surfaces[s.chat.stageID] != item {
		return nil
	}
	return s.AttachmentReader(s.chat.gateway.connection)
}

// A manifest is authoritative even when empty. Keep the same immutable
// checkpoints for surviving IDs so the next same-revision frame cannot
// remount a widget or clear a pending action. Subsequent checkpoints arrive
// over the socket, never resurrect retired IDs from an older HTTP page.
func (chat *conversation) reconcileSurfaces(ids []string) {
	chat.surfaceManifest = true
	next := make(surfaceIndex, len(chat.surfaces))
	for id, item := range chat.surfaces {
		if slices.Contains(ids, id) {
			next[id] = item
			continue
		}
		chat.removeMessage(a2ui.MessageID(id))
	}
	chat.surfaces = next
	for id := range chat.cardRequests {
		if !slices.Contains(ids, id) {
			delete(chat.cardRequests, id)
		}
	}
	if !slices.Contains(ids, chat.stageID) {
		chat.stageID = ""
	}
}
