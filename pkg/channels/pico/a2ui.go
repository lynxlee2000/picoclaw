package pico

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

// Serialize registration, view commits and delivery for the same chat. Never
// hold the connection index lock across disk I/O or a WebSocket write.
type sessionViews struct {
	storage channels.SessionView
	locks   [64]sync.Mutex
}

func (v *sessionViews) lock(id string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return &v.locks[h.Sum32()%uint32(len(v.locks))]
}

func (c *PicoChannel) SetSessionView(storage channels.SessionView) {
	c.views.storage = storage
}

// The caller holds the chat lock. Embedded standalone channels have no session
// backend and share one immutable snapshot among their current connections.
func (c *PicoChannel) present(ctx context.Context, id string, out *transcript.Output) (transcript.Commit, error) {
	if c.views.storage != nil {
		return c.views.storage(ctx, SessionMessageFor(c.Name(), id, ""), out)
	}
	clients := c.sessionConnectionsSnapshot(id)
	var current a2ui.Snapshot
	for _, pc := range clients {
		if pc.view != nil {
			current = *pc.view
			break
		}
	}
	if out == nil {
		return transcript.Commit{Snapshot: current}, nil
	}
	if len(clients) == 0 {
		return transcript.Commit{Snapshot: current}, channels.ErrSendFailed
	}
	next, record, err := out.Apply(current)
	if err != nil {
		return transcript.Commit{Snapshot: current}, err
	}
	for _, pc := range clients {
		pc.view = &next
	}
	return transcript.Commit{Snapshot: next, Delta: record.Delivery}, nil
}

func (c *PicoChannel) snapshotFrame(id string, snapshot a2ui.Snapshot, err error) PicoMessage {
	frame := newMessage(protocol.PicoA2UISnapshot, map[string]any{
		PayloadKeyA2UI:              snapshot,
		protocol.PicoPendingActions: c.messageIDs.pendingActions(id),
	})
	if err != nil {
		frame = newError(protocol.ErrCardsUnavailable, "Could not load saved cards")
	}
	frame.SessionID = id
	return frame
}

// The initial frame precedes queued writes. Registering the connection in the
// same critical section closes the gap between loading the snapshot and subscribing.
func (c *PicoChannel) connectChat(conn *websocket.Conn, id string, limit int, subscribe bool) (*picoConn, error) {
	if id == allSessionsSessionID || !subscribe && c.views.storage != nil {
		return c.createAndAddConnection(conn, id, limit)
	}
	lock := c.views.lock(id)
	lock.Lock()
	defer lock.Unlock()
	current, err := c.present(c.ctx, id, nil)
	var first [][]byte
	if subscribe {
		encoded, marshalErr := json.Marshal(c.snapshotFrame(id, current.Snapshot, err))
		if marshalErr != nil {
			return nil, marshalErr
		}
		first = append(first, encoded)
	}
	pc, err := c.createAndAddConnection(conn, id, limit, first...)
	if err != nil {
		return nil, err
	}
	pc.viewSubscribed = subscribe
	if c.views.storage == nil {
		pc.view = &current.Snapshot
	}
	return pc, nil
}

// RefreshSessionView follows a clear, deletion or rollback. Read inside
// the publication lock so a concurrent update cannot be overwritten.
func (c *PicoChannel) RefreshSessionView(ctx context.Context, chatID string) {
	id := SessionID(chatID)
	lock := c.views.lock(id)
	lock.Lock()
	defer lock.Unlock()
	clients := c.sessionConnectionsSnapshot(id)
	if c.views.storage == nil {
		for _, pc := range clients {
			pc.view = nil
		}
	}
	current, err := c.present(ctx, id, nil)
	frame := c.snapshotFrame(id, current.Snapshot, err)
	var versions map[string]uint64
	for _, pc := range clients {
		if pc.viewSubscribed {
			pc.writeJSON(frame)
		} else if err == nil && pc.textCards != nil {
			if versions == nil {
				versions = cardVersions(current.Cards)
			}
			pc.refreshTextCards(current.Cards, versions)
		}
	}
}

func (c *PicoChannel) sendA2UI(ctx context.Context, msg bus.OutboundMessage) ([]string, error) {
	id := SessionID(msg.ChatID)
	if id == "" || id == allSessionsSessionID {
		return nil, channels.ErrSendFailed
	}
	lock := c.views.lock(id)
	lock.Lock()
	defer lock.Unlock()

	batch, ok := msg.Presentation.(*a2ui.Batch)
	if !ok || batch == nil {
		return nil, fmt.Errorf("%w: missing presentation", channels.ErrSendFailed)
	}
	out := transcript.Output{
		ID: rand.Text(), TurnID: msg.Context.UserRecordID, Text: msg.Content, CreatedAt: time.Now().UTC(),
		Operations: batch.WithFreshInstances().Operations,
	}
	next, err := c.present(ctx, id, &out)
	if err != nil {
		return nil, fmt.Errorf("%w: commit presentation: %w", channels.ErrSendFailed, err)
	}
	payload := map[string]any{
		PayloadKeyContent:            out.Text,
		protocol.PayloadKeyMessageID: out.ID,
		protocol.PayloadKeyTimestamp: out.CreatedAt,
	}
	setTurnID(payload, out.TurnID)
	if len(out.Operations) > 0 {
		payload[PayloadKeyKind] = MessageKindA2UI
		payload[PayloadKeyA2UI] = out.Operations
		payload[protocol.PicoA2UISequence] = next.Sequence
		payload[protocol.PicoA2UIEpoch] = next.Epoch
	} else {
		payload[PayloadKeyFinal] = true
	}
	// Only enqueue a frame once the journal has committed. Socket writers
	// own network I/O. Registration and queue order share the chat lock.
	frame := newMessage(TypeMessageCreate, payload)
	if len(out.Operations) == 0 {
		err = c.broadcastToSession(msg.ChatID, frame)
	} else {
		err = c.broadcastCards(id, frame, next)
	}
	if err != nil && !(c.views.storage != nil && errors.Is(err, channels.ErrSendFailed)) {
		return nil, err
	}
	return []string{out.ID}, nil
}

// Native clients receive one ordered operation batch. Text clients receive
// only the corresponding visible row edits, under stable transcript IDs.
func (c *PicoChannel) broadcastCards(id string, frame PicoMessage, commit transcript.Commit) error {
	delta := commit.Delta
	frame.SessionID = id
	encoded, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	var plain [][]byte
	appendText := func(kind, instance, content string) error {
		data, err := json.Marshal(textCardFrame(id, kind, instance, content))
		if err == nil {
			plain = append(plain, data)
		}
		return err
	}
	clients := c.sessionConnectionsSnapshot(id)
	var versions map[string]uint64
	if slices.ContainsFunc(clients, func(pc *picoConn) bool { return !pc.viewSubscribed }) {
		versions = cardVersions(commit.Cards)
		for _, instance := range delta.Deleted {
			if err := appendText(TypeMessageDelete, instance, ""); err != nil {
				return err
			}
		}
		for _, card := range delta.Created {
			if err := appendText(TypeMessageCreate, card.Surface.InstanceID, card.Fallback); err != nil {
				return err
			}
		}
		for _, card := range delta.Updated {
			if err := appendText(TypeMessageUpdate, card.Surface.InstanceID, card.Fallback); err != nil {
				return err
			}
		}
	}
	var sent bool
	for _, pc := range clients {
		if pc.writer == nil || pc.closed.Load() {
			continue
		}
		if pc.viewSubscribed {
			if pc.writer.Send(encoded) == nil {
				sent = true
			}
		} else {
			allSent := true
			for _, data := range plain {
				if pc.writer.Send(data) == nil {
					sent = true
				} else {
					allSent = false
				}
			}
			if allSent {
				pc.textCards = versions
			}
		}
	}
	if !sent {
		return channels.ErrSendFailed
	}
	return nil
}

func textCardFrame(session, kind, instance, text string) PicoMessage {
	frame := newMessage(kind, map[string]any{
		PayloadKeyKind:               MessageKindA2UI,
		protocol.PayloadKeyMessageID: a2ui.CardMessageID(instance),
		PayloadKeyContent:            text,
	})
	frame.SessionID = session
	return frame
}

func cardVersions(cards []a2ui.Card) map[string]uint64 {
	versions := make(map[string]uint64, len(cards))
	for _, card := range cards {
		versions[card.Surface.InstanceID] = card.Surface.Revision
	}
	return versions
}

// Text clients have no snapshot frame. Diff only the bounded revision index,
// never retain old component trees or replay tool calls to restore captions.
func (pc *picoConn) refreshTextCards(cards []a2ui.Card, versions map[string]uint64) {
	for id := range pc.textCards {
		if _, ok := versions[id]; !ok {
			pc.writeJSON(textCardFrame(pc.sessionID, TypeMessageDelete, id, ""))
		}
	}
	for _, card := range cards {
		id := card.Surface.InstanceID
		if pc.textCards[id] != versions[id] {
			pc.writeJSON(textCardFrame(pc.sessionID, TypeMessageUpdate, id, card.Fallback))
		}
	}
	pc.textCards = versions
}

func actionDoneFrame(id, requestID string) PicoMessage {
	frame := newMessage(protocol.TypeA2UIActionDone, map[string]any{protocol.PayloadKeyRequestID: requestID})
	frame.SessionID = id
	return frame
}

// FinishInteraction shares the subscription lock with snapshotFrame. A new
// subscriber observes either the pending ID and its completion or neither.
func (c *PicoChannel) FinishInteraction(chatID, requestID string) {
	c.finishAction(SessionID(chatID), requestID, nil)
}

func (c *PicoChannel) finishAction(id, requestID string, expected *messageReceipt) {
	lock := c.views.lock(id)
	lock.Lock()
	defer lock.Unlock()
	if !c.messageIDs.completeAction(id, requestID, expected) {
		return
	}
	frame := actionDoneFrame(id, requestID)
	for _, pc := range c.sessionConnectionsSnapshot(id) {
		if pc.viewSubscribed {
			pc.writeJSON(frame)
		}
	}
}

func (c *PicoChannel) InteractionCurrent(
	ctx context.Context,
	chatID string,
	interaction bus.Interaction,
) (bool, error) {
	id := SessionID(chatID)
	lock := c.views.lock(id)
	lock.Lock()
	defer lock.Unlock()
	view, err := c.present(ctx, id, nil)
	if err != nil {
		return false, err
	}
	return view.AtRevision(interaction.TargetID, interaction.InstanceID, interaction.Revision), nil
}

func (c *PicoChannel) prepareAction(payload map[string]any, inbound *bus.InboundMessage) (code, detail string) {
	raw := payload[PayloadKeyA2UI]

	data, err := json.Marshal(raw)
	var event a2ui.ClientMessage
	if err != nil || len(data) > a2ui.MaxBatchBytes || json.Unmarshal(data, &event) != nil ||
		!a2ui.SupportedVersion(
			event.Version,
		) || event.Error != nil || event.Action == nil || strings.TrimSpace(event.Action.Name) == "" {
		return protocol.ErrInvalidCard, "Invalid card action"
	}
	action := event.Action
	id := inbound.Context.Raw["session_id"]
	lock := c.views.lock(id)
	lock.Lock()
	defer lock.Unlock()
	snapshot, err := c.present(c.ctx, id, nil)
	if err == nil {
		err = snapshot.CheckEvent(event)
	}
	if errors.Is(err, a2ui.ErrStaleAction) {
		return protocol.ErrStaleAction, "This card has expired"
	}
	if err != nil {
		return protocol.ErrCardsUnavailable, "Could not load the saved cards"
	}
	inbound.Context.Interaction = &bus.Interaction{
		TargetID:   action.SurfaceID,
		InstanceID: action.InstanceID,
		Revision:   action.Revision,
		Name:       action.Name,
	}
	values, _ := json.Marshal(action.Context)
	inbound.Content = fmt.Sprintf("[A2UI Action] surface=%q action=%q component=%q version=%q\nContext: %s",
		action.SurfaceID, action.Name, action.SourceComponentID, event.Version, values)
	if action.UserMessage != "" {
		inbound.Content += fmt.Sprintf("\nUser message: %q", action.UserMessage)
	}
	return "", ""
}
