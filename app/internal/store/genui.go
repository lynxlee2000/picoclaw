package store

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/genui"
)

var errCardsUnavailable = errors.New("could not load interactive cards")

// cardIndex is immutable after a successful frame. The timeline and the
// window share the same membership even when only one page is loaded.
type cardIndex map[string]genui.Item

func indexCards(cards []genui.Item) cardIndex {
	index := make(cardIndex, len(cards))
	for _, c := range cards {
		index[c.InstanceID] = c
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
	delta     *genui.Delta
	next      genui.Snapshot
	fallback  *ChatMessage
	previewID string
	resync    bool
	err       error
}

type cardPreview struct {
	revision uint64
	turnID   string
	surface  *genui.Item
}

func previewRowID(previewID string) string {
	return "genui-preview-" + previewID
}

func streamActivity(f protocol.StreamFrame) protocol.ActivitySnapshotPayload {
	if f.Type != protocol.EventActivitySnapshot && f.Type != protocol.EventActivityDelta {
		return protocol.ActivitySnapshotPayload{}
	}
	p, _ := protocol.DecodePayload[protocol.ActivitySnapshotPayload](f)
	return p
}

func projectCardFrame(current genui.Snapshot, frame protocol.StreamFrame, created time.Time) cardChange {
	change := cardChange{next: current, turnID: frame.TurnID}
	a := streamActivity(frame)
	if frame.Type == protocol.EventActivitySnapshot {
		var p protocol.GenUISnapshotContent
		if json.Unmarshal(a.Content, &p) != nil {
			return cardChange{err: errCardsUnavailable}
		}
		var items []genui.Item
		if json.Unmarshal(p.Items, &items) != nil {
			return cardChange{err: errCardsUnavailable}
		}
		snapshot, err := genui.RestoreSnapshot(genui.Snapshot{Epoch: p.Epoch, Sequence: p.Sequence, Items: items})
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
	var p protocol.GenUIDeltaContent
	if json.Unmarshal(a.Content, &p) != nil {
		return cardChange{err: errCardsUnavailable}
	}
	epoch, seq := p.Epoch, p.Sequence
	if epoch == "" || len(epoch) > 256 || seq < 1 {
		change.err = errCardsUnavailable
		return change
	}
	if epoch != current.Epoch {
		current = genui.Snapshot{Epoch: epoch}
	}
	if seq <= current.Sequence {
		return change
	}
	if seq != current.Sequence+1 {
		change.resync = true
		return change
	}
	fallback := p.Fallback
	var msgs []genui.Op
	err := json.Unmarshal(p.Operations, &msgs)
	if err == nil {
		for _, op := range msgs {
			if op.InstanceID == "" || op.Revision != 0 && op.Revision != seq {
				// A client-generated identity would never match a gateway action.
				change.err = errCardsUnavailable
				return change
			}
		}
		next, delta, applyErr := current.Apply(msgs, fallback, created)
		if applyErr == nil {
			for _, op := range msgs {
				if op.Kind != genui.OpDelete && !next.AtRevision(op.ID, op.InstanceID, seq) {
					change.resync = true
					return change
				}
			}
			if _, err := genui.RestoreSnapshot(next); err != nil {
				change.err = errCardsUnavailable
				return change
			}
			change.next = next
			change.delta = delta
			change.previewID = p.PreviewID
			return change
		}
	}
	change.err = errCardsUnavailable
	// An invalid update leaves the previous card intact. An invalid creation
	// can still show the same fallback as a text client.
	if fallback != "" && (len(msgs) == 0 || !hasItem(current, msgs[0].ID)) {
		change.fallback = &ChatMessage{ID: firstText(a.MessageID, frame.ID), Kind: genui.PresentationType, Text: fallback, Done: true, CreatedAt: created}
	}
	return change
}

func (change cardChange) restoresRetiredCard(previous genui.Snapshot, active cardIndex) bool {
	if !change.snapshot || active == nil || previous.Epoch != change.next.Epoch {
		return false
	}
	for _, card := range change.next.Items {
		if _, ok := active[card.InstanceID]; !ok && change.next.Sequence <= previous.Sequence {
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
	chat.cards, chat.activeCards, chat.cardError = change.next, indexCards(change.next.Items), nil
	if item, ok := chat.activeCards[chat.stageID]; !ok {
		chat.stageID = ""
		chat.stageRevision = 0
	} else if chat.stageRevision != 0 {
		found := false
		for _, v := range item.History {
			if v.Revision == chat.stageRevision {
				found = true
				break
			}
		}
		if !found {
			chat.stageRevision = 0
		}
	}
	for id, req := range chat.cardRequests {
		old, now := active[id], chat.activeCards[id]
		// On reconnect unacknowledged requests are replayed with the same ID.
		if now.InstanceID == "" || old.InstanceID == "" || now.Revision != old.Revision || change.snapshot && req.acked && !change.pending[req.id] {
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
	for _, created := range change.delta.Created {
		if item := chat.activeCards[created.InstanceID]; item.Canvas != nil && item.Canvas.Placement == genui.PlacementStage && active[item.InstanceID].InstanceID == "" {
			chat.pendingStage = item.InstanceID
		}
	}
	chat.retireCardRows(active, change.delta)
	promoted := false
	if change.previewID != "" {
		delete(chat.cardPreviews, change.previewID)
		pRowID := previewRowID(change.previewID)
		if len(change.delta.Created) > 0 {
			if idx := chat.index(pRowID); idx >= 0 {
				first := change.delta.Created[0]
				row := cardRow(first.InstanceID, first.Fallback, first.CreatedAt)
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
		row := cardRow(card.InstanceID, card.Fallback, card.CreatedAt)
		row.TurnID = firstText(change.turnID, chat.turnID)
		chat.addMessage(row)
	}
	return true
}

func (chat *conversation) applyCardPreview(frame protocol.StreamFrame, created time.Time) {
	a := streamActivity(frame)
	var p protocol.GenUIPreviewContent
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
	if p.State != "streaming" {
		return
	}
	if prev, ok := chat.cardPreviews[previewID]; ok && p.Revision != 0 && p.Revision <= prev.revision {
		return
	}
	surf := genui.Item{InstanceID: rowID, Title: p.Title, Revision: p.Revision, Kind: genui.Kind(p.Kind)}
	switch surf.Kind {
	case genui.KindCanvas:
		surf.Canvas = &genui.CanvasDoc{Source: p.CanvasChunk, Kind: genui.CanvasKind(p.CanvasKind)}
	case genui.KindCard:
		if json.Unmarshal(p.Card, &surf.Card) != nil || surf.Card == nil || surf.Card.Validate() != nil {
			return
		}
	default:
		return
	}
	if chat.cardPreviews == nil {
		chat.cardPreviews = make(map[string]cardPreview)
	}
	turnID := firstText(frame.TurnID, chat.turnID)
	chat.cardPreviews[previewID] = cardPreview{revision: p.Revision, turnID: turnID, surface: &surf}
	if idx := chat.index(rowID); idx >= 0 {
		m := chat.edit(idx)
		if m.TurnID == "" {
			m.TurnID = turnID
		}
		return
	}
	chat.addMessage(ChatMessage{
		ID:            rowID,
		Kind:          genui.PresentationType,
		cardPreviewID: previewID,
		TurnID:        turnID,
		Done:          false,
		delivery:      deliveryTemporary,
		CreatedAt:     created,
	})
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

func hasItem(s genui.Snapshot, id string) bool {
	for _, i := range s.Items {
		if i.ID == id {
			return true
		}
	}
	return false
}
func (s *AppStore) OpenStage(id string, revision uint64) {
	s.mu.Lock()
	if chat := s.chat; chat != nil && (id == "" || chat.activeCards[id].InstanceID != "") {
		chat.pendingStage = ""
		chat.stageID, chat.stageRevision = id, revision
	}
	s.mu.Unlock()
	s.notify()
}
func (s *AppStore) StageItem() (genui.Item, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chat == nil {
		return genui.Item{}, 0
	}
	return s.chat.activeCards[s.chat.stageID], s.chat.stageRevision
}

// ConsumeStageRequest consumes live creations once, never snapshot replay or updates.
func (s *AppStore) ConsumeStageRequest(wide bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if chat := s.chat; chat != nil && chat.pendingStage != "" {
		id := chat.pendingStage
		chat.pendingStage = ""
		if item := chat.activeCards[id]; wide && item.Canvas != nil && item.Canvas.Placement == genui.PlacementStage {
			chat.stageID, chat.stageRevision = id, 0
		}
	}
}
