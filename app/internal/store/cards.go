package store

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

var errCardsUnavailable = errors.New("could not load interactive cards")

// cardIndex is immutable after a successful frame. The timeline and the
// window share the same membership even when only one page is loaded.
type cardIndex map[string]a2ui.Card

func indexCards(cards []a2ui.Card) cardIndex {
	index := make(cardIndex, len(cards))
	for _, c := range cards {
		index[c.Surface.InstanceID] = c
	}
	return index
}

// An acknowledgement confirms transport only. Keep the card busy until
// its revision changes, the turn finishes or the corresponding request fails.
type cardRequest struct {
	id    string
	acked bool
}

func (chat *conversation) ackCardRequest(id string) {
	for instance, req := range chat.cardRequests {
		if req.id == id {
			req.acked = true
			chat.cardRequests[instance] = req
		}
	}
}

func (chat *conversation) finishCardRequest(id string) {
	if id == "" {
		return
	}
	for instance, req := range chat.cardRequests {
		if id == req.id {
			delete(chat.cardRequests, instance)
		}
	}
}

type cardChange struct {
	turnID    string
	snapshot  bool
	pending   map[string]bool
	delta     *a2ui.Delta
	next      a2ui.Snapshot
	fallback  *ChatMessage
	previewID string
	resync    bool
	err       error
}

type cardPreview struct {
	previewID       string
	targetSurfaceID string
	revision        uint64
	turnID          string
	surface         *a2ui.Surface
}

func previewRowID(previewID string) string {
	return "a2ui-preview-" + previewID
}

func streamActivity(f protocol.StreamFrame) protocol.ActivitySnapshotPayload {
	if f.Type != protocol.EventActivitySnapshot && f.Type != protocol.EventActivityDelta {
		return protocol.ActivitySnapshotPayload{}
	}
	p, _ := protocol.DecodePayload[protocol.ActivitySnapshotPayload](f)
	return p
}

func projectCardFrame(current a2ui.Snapshot, frame protocol.StreamFrame, created time.Time) cardChange {
	change := cardChange{next: current, turnID: frame.TurnID}
	a := streamActivity(frame)
	if frame.Type == protocol.EventActivitySnapshot {
		var p protocol.A2UISurfaceSnapshotContent
		if json.Unmarshal(a.Content, &p) != nil {
			return cardChange{err: errCardsUnavailable}
		}
		snapshot, err := a2ui.DecodeSnapshot(p.Snapshot)
		if err != nil {
			change.err = errCardsUnavailable
			return change
		}
		if snapshot.Epoch != current.Epoch || snapshot.Sequence >= current.Sequence {
			change.next = snapshot
			change.snapshot = true
			change.pending = make(map[string]bool, len(p.PendingActions))
			for _, id := range p.PendingActions {
				change.pending[id] = true
			}
		}
		return change
	}
	var p protocol.A2UISurfaceDeltaContent
	if json.Unmarshal(a.Content, &p) != nil {
		return cardChange{err: errCardsUnavailable}
	}
	epoch, seq := p.Epoch, p.Sequence
	if epoch == "" || len(epoch) > a2ui.MaxIDBytes || seq < 1 {
		change.err = errCardsUnavailable
		return change
	}
	if epoch != current.Epoch {
		current = a2ui.Snapshot{Epoch: epoch}
	}
	if seq <= current.Sequence {
		return change
	}
	if seq != current.Sequence+1 {
		change.resync = true
		return change
	}
	fallback := p.Fallback
	msgs, err := a2ui.ParseMessages(p.Operations)
	if err == nil {
		for _, op := range msgs {
			if op.CreateSurface != nil && op.CreateSurface.InstanceID == "" {
				// A client-generated identity would never match a gateway action.
				change.err = errCardsUnavailable
				return change
			}
		}
		next, delta, applyErr := current.Apply(msgs, fallback, created)
		if applyErr == nil {
			change.next = next
			change.delta = delta
			change.previewID = p.PreviewID
			return change
		}
	}
	change.err = errCardsUnavailable
	// An invalid update leaves the previous card intact. An invalid creation
	// can still show the same fallback as a text client.
	if fallback != "" && (len(msgs) == 0 || !current.Has(msgs[0].SurfaceID())) {
		change.fallback = &ChatMessage{ID: firstText(a.MessageID, frame.ID), Kind: a2ui.PresentationType, Text: fallback, Done: true, CreatedAt: created}
	}
	return change
}

func (change cardChange) restoresRetiredCard(previous a2ui.Snapshot, active cardIndex) bool {
	if !change.snapshot || active == nil || previous.Epoch != change.next.Epoch {
		return false
	}
	for _, card := range change.next.Cards {
		if _, ok := active[card.Surface.InstanceID]; !ok && card.CreatedSeq <= previous.Sequence {
			return true
		}
	}
	return false
}

func (chat *conversation) commitCard(change cardChange) bool {
	switch {
	case change.resync:
		if chat.stream != nil {
			chat.stream.Reconnect()
		}
		return false
	case change.err != nil:
		chat.cardError = change.err
		if m := change.fallback; m != nil {
			row := chat.editOutput(chat.index(m.ID), m.ID, m.Kind, change.turnID, m.CreatedAt)
			row.Text, row.Done = m.Text, true
		}
		return true
	case !change.snapshot && change.delta == nil:
		// A duplicate frame has no effect, even on pending requests and errors.
		return false
	}
	previous, active := chat.cards, chat.activeCards
	chat.cards, chat.activeCards, chat.cardError = change.next, indexCards(change.next.Cards), nil
	for id, req := range chat.cardRequests {
		old, now := active[id].Surface, chat.activeCards[id].Surface
		// On reconnect unacknowledged requests are replayed with the same ID.
		if now == nil || old == nil || now.Revision != old.Revision || change.snapshot && req.acked && !change.pending[req.id] {
			delete(chat.cardRequests, id)
		}
	}
	if change.snapshot {
		chat.clearAllPreviews()
		if !chat.history.opening() {
			if active != nil {
				chat.appendNewCards(previous.Epoch, previous.Sequence)
			} else {
				chat.appendNewCards(chat.history.cardEpoch, chat.history.cardSequence)
			}
		}
		return true
	}
	chat.retireCardRows(active, change.delta)
	for _, card := range change.delta.Updated {
		chat.clearPreviewsForTarget(card.Surface.ID)
	}
	promoted := false
	if change.previewID != "" {
		delete(chat.cardPreviews, change.previewID)
		pRowID := previewRowID(change.previewID)
		if len(change.delta.Created) > 0 {
			if idx := chat.index(pRowID); idx >= 0 {
				first := change.delta.Created[0]
				row := cardRow(first.Surface.InstanceID, first.Fallback, first.CreatedAt)
				row.TurnID = firstText(change.turnID, chat.turnID)
				row.delivery = deliveryLive
				chat.renameMessage(idx, row.ID)
				m := chat.edit(idx)
				*m = row
				promoted = true
			}
		} else {
			chat.removeMessage(pRowID)
		}
	}
	start := 0
	if promoted {
		start = 1
	}
	for _, card := range change.delta.Created[start:] {
		row := cardRow(card.Surface.InstanceID, card.Fallback, card.CreatedAt)
		row.TurnID = firstText(change.turnID, chat.turnID)
		chat.addMessage(row)
	}
	return true
}

func (chat *conversation) applyCardPreview(frame protocol.StreamFrame, created time.Time) {
	a := streamActivity(frame)
	var p protocol.A2UIPreviewContent
	if json.Unmarshal(a.Content, &p) != nil {
		return
	}
	previewID := strings.TrimSpace(p.PreviewID)
	if previewID == "" {
		return
	}
	rowID := previewRowID(previewID)
	if p.State == "clear" {
		delete(chat.cardPreviews, previewID)
		chat.removeMessage(rowID)
		return
	}
	if p.State != "streaming" || len(p.Surface) == 0 {
		return
	}
	if prev, ok := chat.cardPreviews[previewID]; ok && p.Revision != 0 && p.Revision <= prev.revision {
		return
	}
	var surf a2ui.Surface
	if err := json.Unmarshal(p.Surface, &surf); err != nil || surf.RootID() == "" {
		return
	}
	if err := surf.ValidateRender(); err != nil {
		return
	}
	if surf.InstanceID == "" {
		surf.InstanceID = "preview-" + previewID
	}
	if surf.Revision == 0 {
		surf.Revision = p.Revision
	}
	if surf.Revision == 0 {
		surf.Revision = 1
	}
	if chat.cardPreviews == nil {
		chat.cardPreviews = make(map[string]cardPreview)
	}
	turnID := firstText(frame.TurnID, chat.turnID)
	target := strings.TrimSpace(p.TargetSurfaceID)
	chat.cardPreviews[previewID] = cardPreview{
		previewID:       previewID,
		targetSurfaceID: target,
		revision:        surf.Revision,
		turnID:          turnID,
		surface:         &surf,
	}
	if target != "" && chat.cards.Has(target) {
		// In-place preview over an existing card: no separate preview row needed.
		chat.removeMessage(rowID)
		return
	}
	if idx := chat.index(rowID); idx >= 0 {
		m := chat.edit(idx)
		if m.TurnID == "" {
			m.TurnID = turnID
		}
		return
	}
	chat.addMessage(ChatMessage{
		ID:            rowID,
		Kind:          a2ui.PresentationType,
		cardPreviewID: previewID,
		TurnID:        turnID,
		Done:          false,
		delivery:      deliveryTemporary,
		CreatedAt:     created,
	})
}

func (chat *conversation) previewForTarget(surfaceID string) (cardPreview, bool) {
	if surfaceID == "" || len(chat.cardPreviews) == 0 {
		return cardPreview{}, false
	}
	var best cardPreview
	found := false
	for _, pv := range chat.cardPreviews {
		if pv.targetSurfaceID == surfaceID && (!found || pv.revision > best.revision) {
			best = pv
			found = true
		}
	}
	return best, found
}

func (chat *conversation) clearPreviewsForTarget(surfaceID string) {
	if surfaceID == "" || len(chat.cardPreviews) == 0 {
		return
	}
	for id, pv := range chat.cardPreviews {
		if pv.targetSurfaceID == surfaceID {
			delete(chat.cardPreviews, id)
			chat.removeMessage(previewRowID(id))
		}
	}
}

func (chat *conversation) clearTurnPreviews(turnID string) {
	if len(chat.cardPreviews) == 0 {
		return
	}
	for id, pv := range chat.cardPreviews {
		if turnID == "" || pv.turnID == "" || pv.turnID == turnID {
			delete(chat.cardPreviews, id)
			chat.removeMessage(previewRowID(id))
		}
	}
}

func (chat *conversation) clearAllPreviews() {
	for id := range chat.cardPreviews {
		chat.removeMessage(previewRowID(id))
	}
	clear(chat.cardPreviews)
}
