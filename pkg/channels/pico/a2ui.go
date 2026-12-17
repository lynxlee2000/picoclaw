package pico

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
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

func (c *PicoChannel) snapshotFrame(id string, s a2ui.Snapshot, loadErr error) protocol.StreamFrame {
	raw, err := json.Marshal(s)
	if loadErr != nil || err != nil {
		return rejected("", protocol.ErrCardsUnavailable, "Could not load saved cards")
	}
	f, _ := protocol.NewActivityFrame(protocol.EventActivitySnapshot, id, "", "", protocol.ActivityA2UISurface, protocol.A2UISurfaceSnapshotContent{
		Epoch:          s.Epoch,
		Sequence:       s.Sequence,
		PendingActions: c.messageIDs.pendingActions(id),
		Snapshot:       raw,
	})
	return f
}

func (c *PicoChannel) connectChat(conn *websocket.Conn, id string, limit int, client protocol.ClientCapabilities) (*picoConn, error) {
	agent := protocol.DefaultAgentCapabilities(config.GetVersion(), c.config.Streaming.Enabled)
	caps := protocol.NegotiateCapabilities(client, agent)
	lock := c.views.lock(id)
	lock.Lock()
	defer lock.Unlock()
	frames := []protocol.StreamFrame{protocol.MustStreamFrame(protocol.FrameServerHello, id, "", protocol.ServerHelloPayload{
		ProtocolVersion:        protocol.StreamProtocolVersion,
		AgentCapabilities:      agent,
		NegotiatedCapabilities: caps,
	})}
	var current transcript.Commit
	if id != allSessionsSessionID && (caps.HasA2UI() || c.views.storage == nil) {
		var err error
		current, err = c.present(c.ctx, id, nil)
		if caps.HasA2UI() {
			frames = append(frames, c.snapshotFrame(id, current.Snapshot, err))
		}
	}
	c.typingMu.Lock()
	defer c.typingMu.Unlock()
	var first [][]byte
	for _, f := range append(frames, c.replay(id, caps.Streaming)...) {
		for _, out := range channels.ProjectFrame(f, caps) {
			raw, err := json.Marshal(out)
			if err != nil {
				return nil, err
			}
			first = append(first, raw)
		}
	}
	pc, err := c.createAndAddConnection(conn, id, limit, caps, first...)
	if err == nil && c.views.storage == nil {
		pc.view = &current.Snapshot
	}
	return pc, err
}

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
		if pc.caps.HasA2UI() {
			pc.project(frame)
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
	if len(out.Operations) == 0 {
		err = c.sendFrames(id, messageFrames(out.TurnID, out.ID, "", out.Text, false, true, true, true, protocol.TextMessageEndPayload{Final: true}))
	} else {
		raw, e := json.Marshal(out.Operations)
		if e != nil {
			return nil, e
		}
		frame, e := protocol.NewActivityFrame(protocol.EventActivityDelta, id, out.TurnID, out.ID, protocol.ActivityA2UISurface, protocol.A2UISurfaceDeltaContent{
			Epoch:      next.Epoch,
			Sequence:   next.Sequence,
			Operations: raw,
			Fallback:   out.Text,
			PreviewID:  batch.PreviewID,
		})
		if e != nil {
			return nil, e
		}
		err = c.broadcastCards(id, frame, next)
	}
	if err != nil && !(c.views.storage != nil && errors.Is(err, channels.ErrSendFailed)) {
		return nil, err
	}
	return []string{out.ID}, nil
}

// Native clients receive one ordered operation batch. Text clients receive
// only the corresponding visible row edits, under stable transcript IDs.
func (c *PicoChannel) broadcastCards(id string, frame protocol.StreamFrame, commit transcript.Commit) error {
	versions := cardVersions(commit.Cards)
	sent := false
	for _, pc := range c.sessionConnectionsSnapshot(id) {
		if pc.caps.HasA2UI() {
			if pc.project(frame) == nil {
				sent = true
			}
			continue
		}
		// Plain peers track stable surface instances, even for multi-card batches.
		ok := true
		for _, instance := range commit.Delta.Deleted {
			if pc.retractCard(instance) != nil {
				ok = false
			}
		}
		for _, cards := range [][]a2ui.Card{commit.Delta.Created, commit.Delta.Updated} {
			for _, card := range cards {
				if pc.textCard(frame.TurnID, card) != nil {
					ok = false
				}
			}
		}
		if ok {
			pc.textCards = versions
			sent = true
		}
	}
	if !sent {
		return channels.ErrSendFailed
	}
	return nil
}

func (pc *picoConn) retractCard(id string) error {
	f := custom("", protocol.CustomMessageRetract, protocol.MessageRetractEventValue{MessageID: a2ui.CardMessageID(id)})
	f.SessionID = pc.sessionID
	return pc.project(f)
}

func (pc *picoConn) textCard(turn string, card a2ui.Card) error {
	f, err := protocol.NewActivityFrame(protocol.EventActivityDelta, pc.sessionID, turn, a2ui.CardMessageID(card.Surface.InstanceID), protocol.ActivityA2UISurface, protocol.A2UISurfaceDeltaContent{Fallback: card.Fallback})
	if err != nil {
		return err
	}
	return pc.project(f)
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
			_ = pc.retractCard(id)
		}
	}
	for _, card := range cards {
		id := card.Surface.InstanceID
		if pc.textCards[id] != versions[id] {
			_ = pc.textCard("", card)
		}
	}
	pc.textCards = versions
}

func actionDoneFrame(id, requestID string) protocol.StreamFrame {
	return protocol.MustStreamFrame(protocol.FrameInteractionDone, id, "", protocol.InteractionDonePayload{RequestID: requestID})
}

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
		if pc.caps.HasA2UI() {
			pc.project(frame)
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

func (c *PicoChannel) prepareAction(data json.RawMessage, inbound *bus.InboundMessage) (code, detail string) {
	var event a2ui.ClientMessage
	if len(data) > a2ui.MaxBatchBytes || json.Unmarshal(data, &event) != nil ||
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
