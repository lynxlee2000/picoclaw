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

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/genui"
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
	var current genui.Snapshot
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
	return transcript.Commit{Snapshot: next, Delta: record.Presentation}, nil
}

func (c *PicoChannel) snapshotFrame(id string, s genui.Snapshot, loadErr error, caps bus.ClientCapabilities) protocol.StreamFrame {
	s.Items = slices.DeleteFunc(slices.Clone(s.Items), func(i genui.Item) bool { return !supportsItem(caps, i) })
	if s.Items == nil {
		s.Items = []genui.Item{}
	}
	raw, err := json.Marshal(s.Items)
	if loadErr != nil || err != nil {
		return rejected("", protocol.ErrCardsUnavailable, "Could not load saved presentations")
	}
	f, _ := protocol.NewActivityFrame(protocol.EventActivitySnapshot, id, "", "", protocol.ActivityGenUISnapshot, protocol.GenUISnapshotContent{
		Epoch:          s.Epoch,
		Sequence:       s.Sequence,
		PendingActions: c.messageIDs.pendingActions(id),
		Items:          raw,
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
	if id != allSessionsSessionID && (caps.HasGenUI() || c.views.storage == nil) {
		var err error
		current, err = c.present(c.ctx, id, nil)
		if caps.HasGenUI() {
			frames = append(frames, c.snapshotFrame(id, current.Snapshot, err, caps))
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

	var versions map[string]uint64
	for _, pc := range clients {
		if pc.caps.HasGenUI() {
			pc.project(c.snapshotFrame(id, current.Snapshot, err, pc.caps))
		} else if err == nil && pc.textCards != nil {
			if versions == nil {
				versions = cardVersions(current.Items)
			}
			pc.refreshTextCards(current.Items, versions)
		}
	}
}

func (c *PicoChannel) sendGenUI(ctx context.Context, msg bus.OutboundMessage) ([]string, error) {
	id := SessionID(msg.ChatID)
	if id == "" || id == allSessionsSessionID {
		return nil, channels.ErrSendFailed
	}
	lock := c.views.lock(id)
	lock.Lock()
	defer lock.Unlock()

	batch, ok := msg.Presentation.(*genui.Batch)
	if !ok || batch == nil {
		return nil, fmt.Errorf("%w: missing presentation", channels.ErrSendFailed)
	}
	out := transcript.Output{
		ID: rand.Text(), TurnID: msg.Context.UserRecordID, Text: msg.Content, CreatedAt: time.Now().UTC(),
		Operations: slices.Clone(batch.Operations),
	}
	// The model cannot choose an instance or revision. Copy the authoritative
	// identities into the live operations only after the journal commit.
	for j := range out.Operations {
		out.Operations[j].InstanceID = ""
		out.Operations[j].Revision = 0
	}
	next, err := c.present(ctx, id, &out)
	if err != nil {
		return nil, fmt.Errorf("%w: commit presentation: %w", channels.ErrSendFailed, err)
	}
	if len(out.Operations) == 0 {
		err = c.sendFrames(id, messageFrames(out.TurnID, out.ID, "", out.Text, false, true, true, true, protocol.TextMessageEndPayload{Final: true}))
	} else {
		deleted := 0
		for j, op := range out.Operations {
			if op.Kind == genui.OpDelete {
				out.Operations[j].InstanceID = next.Delta.Deleted[deleted]
				deleted++
				continue
			}
			for _, item := range next.Items {
				if item.ID == op.ID {
					out.Operations[j].InstanceID = item.InstanceID
					out.Operations[j].Revision = item.Revision
					break
				}
			}
		}
		raw, e := json.Marshal(out.Operations)
		if e != nil {
			return nil, e
		}
		frame, e := protocol.NewActivityFrame(protocol.EventActivityDelta, id, out.TurnID, out.ID, protocol.ActivityGenUIDelta, protocol.GenUIDeltaContent{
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
	versions := cardVersions(commit.Items)
	sent := false
	for _, pc := range c.sessionConnectionsSnapshot(id) {
		if pc.caps.HasGenUI() {
			unsupported := func(i genui.Item) bool { return !supportsItem(pc.caps, i) }
			if slices.ContainsFunc(commit.Delta.Created, unsupported) || slices.ContainsFunc(commit.Delta.Updated, unsupported) {
				// A partial client must advance its cursor even for unsupported edits.
				if pc.project(c.snapshotFrame(id, commit.Snapshot, nil, pc.caps)) != nil {
					continue
				}
				for _, items := range [][]genui.Item{commit.Delta.Created, commit.Delta.Updated} {
					for _, i := range items {
						if unsupported(i) {
							_ = pc.textCard(frame.TurnID, i)
						}
					}
				}
				sent = true
				continue
			}
			if pc.project(frame) == nil {
				sent = true
			}
			continue
		}
		// Plain peers track stable item instances, even for multi-card batches.
		ok := true
		for _, instance := range commit.Delta.Deleted {
			if pc.retractCard(instance) != nil {
				ok = false
			}
		}
		for _, cards := range [][]genui.Item{commit.Delta.Created, commit.Delta.Updated} {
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
	f := custom("", protocol.CustomMessageRetract, protocol.MessageRetractEventValue{MessageID: genui.CardMessageID(id)})
	f.SessionID = pc.sessionID
	return pc.project(f)
}

func (pc *picoConn) textCard(turn string, card genui.Item) error {
	for _, f := range messageFrames(turn, genui.CardMessageID(card.InstanceID), "", card.Fallback, false, true, true, true, protocol.TextMessageEndPayload{Final: true}) {
		f.SessionID = pc.sessionID
		if err := pc.project(f); err != nil {
			return err
		}
	}
	return nil
}

func cardVersions(cards []genui.Item) map[string]uint64 {
	versions := make(map[string]uint64, len(cards))
	for _, card := range cards {
		versions[card.InstanceID] = card.Revision
	}
	return versions
}

// Text clients have no snapshot frame. Diff only the bounded revision index,
// never retain old component trees or replay tool calls to restore captions.
func (pc *picoConn) refreshTextCards(cards []genui.Item, versions map[string]uint64) {
	for id := range pc.textCards {
		if _, ok := versions[id]; !ok {
			_ = pc.retractCard(id)
		}
	}
	for _, card := range cards {
		id := card.InstanceID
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
		if pc.caps.HasGenUI() {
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

func (c *PicoChannel) prepareGenUIEvent(data json.RawMessage, inbound *bus.InboundMessage) (code, detail string) {
	var action genui.ClientEvent
	if len(data) > genui.MaxActionPayloadBytes+4096 || json.Unmarshal(data, &action) != nil || strings.TrimSpace(action.Name) == "" {
		return protocol.ErrInvalidCard, "Invalid GenUI event"
	}
	id := inbound.Context.Raw["session_id"]
	lock := c.views.lock(id)
	lock.Lock()
	defer lock.Unlock()
	snapshot, err := c.present(c.ctx, id, nil)
	if err == nil {
		err = snapshot.CheckEvent(action)
		if err == nil {
			for _, i := range snapshot.Items {
				if i.ID == action.ID && !supportsItem(inbound.Context.Capabilities, i) {
					return protocol.ErrInvalidCard, "Unsupported GenUI event"
				}
			}
		}
	}
	if errors.Is(err, genui.ErrStaleAction) {
		return protocol.ErrStaleAction, "This interaction has expired"
	}
	if err != nil {
		return protocol.ErrCardsUnavailable, "Could not load saved presentations"
	}
	inbound.Context.Interaction = &bus.Interaction{
		Kind:       string(action.Kind),
		TargetID:   action.ID,
		InstanceID: action.InstanceID,
		Revision:   action.Revision,
		Name:       action.Name,
	}
	values, _ := json.Marshal(action.Payload)
	inbound.Content = fmt.Sprintf("[GenUI] %s id=%q event=%q payload=%s", action.Kind, action.ID, action.Name, values)
	if action.UserMessage != "" {
		inbound.Content += fmt.Sprintf("\nUser message: %q", action.UserMessage)
	}
	return "", ""
}

func supportsItem(c bus.ClientCapabilities, i genui.Item) bool {
	var k string
	if i.Canvas != nil {
		k = string(i.Canvas.Kind)
	}
	return c.SupportsGenUI(string(i.Kind), k)
}
