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

	"github.com/sipeed/picoclaw/pkg/genui/adapters/a2ui"
	"github.com/sipeed/picoclaw/pkg/genui/adapters/mcpapp"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/logger"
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

func visibleItemsForCaps(s genui.Snapshot, caps bus.ClientCapabilities) []genui.Item {
	items := slices.DeleteFunc(slices.Clone(s.Items), func(i genui.Item) bool { return !supportsItem(caps, i) })
	if items == nil {
		return []genui.Item{}
	}
	return items
}

func itemIDSet(items []genui.Item) map[string]struct{} {
	set := make(map[string]struct{}, len(items))
	for _, item := range items {
		set[item.InstanceID] = struct{}{}
	}
	return set
}

const maxSnapshotPayloadBytes = protocol.MaxStreamFrameBytes - 64*1024

func marshalBoundedSnapshot(items []genui.Item, a2uiOnly bool) ([]byte, []genui.Item, error) {
	encode := func(list []genui.Item) ([]byte, error) {
		if a2uiOnly {
			messages := []a2ui.Message{}
			for _, item := range list {
				if a, e := a2ui.EncodeFromItem(item); e == nil {
					messages = append(messages, a...)
				}
			}
			return json.Marshal(messages)
		}
		return json.Marshal(list)
	}
	raw, err := encode(items)
	if err != nil || len(raw) <= maxSnapshotPayloadBytes {
		return raw, items, err
	}
	// First drop optional Canvas revision history to stay under the WebSocket frame limit.
	trimmed := make([]genui.Item, len(items))
	for i, item := range items {
		item.History = nil
		trimmed[i] = item
	}
	raw, err = encode(trimmed)
	if err != nil || len(raw) <= maxSnapshotPayloadBytes {
		return raw, trimmed, err
	}
	// If still over budget, drop oldest items so reconnect always recovers cleanly.
	for len(trimmed) > 1 {
		trimmed = trimmed[1:]
		raw, err = encode(trimmed)
		if err != nil || len(raw) <= maxSnapshotPayloadBytes {
			return raw, trimmed, err
		}
	}
	return raw, trimmed, err
}

func (c *PicoChannel) snapshotFrame(id string, s genui.Snapshot, loadErr error, caps bus.ClientCapabilities) protocol.StreamFrame {
	f, _ := c.snapshotFrameWithVisible(id, s, loadErr, caps)
	return f
}

func (c *PicoChannel) snapshotFrameWithVisible(id string, s genui.Snapshot, loadErr error, caps bus.ClientCapabilities) (protocol.StreamFrame, map[string]struct{}) {
	items := visibleItemsForCaps(s, caps)
	raw, delivered, err := marshalBoundedSnapshot(items, caps.A2UIOnly())
	if loadErr != nil || err != nil {
		return rejected("", protocol.ErrCardsUnavailable, "Could not load saved presentations"), nil
	}
	f, _ := protocol.NewActivityFrame(
		protocol.EventActivitySnapshot,
		id,
		"",
		"genui:session",
		protocol.ActivityGenUISnapshot,
		protocol.GenUISnapshotContent{
			Epoch:          s.Epoch,
			Sequence:       s.Sequence,
			PendingActions: c.messageIDs.pendingActions(id),
			Items:          raw,
		},
	)
	return f, itemIDSet(delivered)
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
	var visible map[string]struct{}
	if id != allSessionsSessionID && (caps.HasGenUI() || c.views.storage == nil) {
		var err error
		current, err = c.present(c.ctx, id, nil)
		if caps.HasGenUI() {
			var snap protocol.StreamFrame
			snap, visible = c.snapshotFrameWithVisible(id, current.Snapshot, err, caps)
			frames = append(frames, snap)
		}
	}
	c.typingMu.Lock()
	defer c.typingMu.Unlock()
	var first [][]byte
	var output eventStream
	for _, f := range append(frames, c.replay(id, caps.Streaming)...) {
		for _, out := range channels.ProjectFrame(f, caps) {
			raw, err := json.Marshal(output.route(out))
			if err != nil {
				return nil, err
			}
			first = append(first, raw)
		}
	}
	pc, err := c.createAndAddConnection(conn, id, limit, caps, output, first...)
	if err == nil {
		if visible != nil {
			pc.visibleGenUI = visible
		}
		if c.views.storage == nil {
			pc.view = &current.Snapshot
		}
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
		pc.clearAppContexts()
		if pc.caps.HasGenUI() {
			snap, visible := c.snapshotFrameWithVisible(id, current.Snapshot, err, pc.caps)
			if pc.project(snap) == nil && visible != nil {
				pc.visibleGenUI = visible
			}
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
		Operations: slices.Clone(batch.Operations), CheckUpdate: batch.CheckUpdate,
	}
	// The model cannot choose an instance or revision. Copy the authoritative
	// identities into the live operations only after the journal commit.
	for j := range out.Operations {
		out.Operations[j].InstanceID = ""
		out.Operations[j].Revision = 0
	}
	// Compare under the session lock so concurrent polls cannot invalidate
	// an unchanged interactive surface between the read and the commit.
	if batch.SkipUnchanged && len(out.Operations) > 0 {
		if current, e := c.present(ctx, id, nil); e == nil {
			if ids, unchanged := allOpsUnchanged(current.Items, out.Operations, out.Text); unchanged {
				return ids, nil
			}
		}
	}
	next, err := c.present(ctx, id, &out)
	if err != nil {
		return nil, fmt.Errorf("%w: commit presentation: %w", channels.ErrSendFailed, err)
	}
	if len(out.Operations) == 0 {
		err = c.sendFrames(
			id,
			messageFrames(out.TurnID, out.ID, "", out.Text, false, true, true, true, protocol.TextMessageEndPayload{}),
		)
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
		frame, e := protocol.NewActivityFrame(
			protocol.EventActivitySnapshot,
			id,
			out.TurnID,
			out.ID,
			protocol.ActivityGenUIDelta,
			protocol.GenUIDeltaContent{
				Epoch:      next.Epoch,
				Sequence:   next.Sequence,
				Operations: raw,
				Fallback:   out.Text,
				PreviewID:  batch.PreviewID,
			},
		)
		if e != nil {
			return nil, e
		}
		err = c.broadcastCards(id, frame, next, out.Operations)
	}
	if err != nil && !(c.views.storage != nil && errors.Is(err, channels.ErrSendFailed)) {
		return nil, err
	}
	return []string{out.ID}, nil
}

// Native clients receive one ordered operation batch. Text clients receive
// only the corresponding visible row edits, under stable transcript IDs.
func (c *PicoChannel) broadcastCards(id string, frame protocol.StreamFrame, commit transcript.Commit, ops []genui.Op) error {
	versions := cardVersions(commit.Items)
	sent := false
	for _, pc := range c.sessionConnectionsSnapshot(id) {
		pc.pruneAppContexts(func(a *bus.AppModelContext) bool {
			return commit.AtRevision(a.TargetID, a.InstanceID, a.Revision)
		})
		if pc.caps.HasGenUI() {
			if pc.caps.A2UIOnly() {
				if len(commit.Delta.Evicted) > 0 {
					snap, visible := c.snapshotFrameWithVisible(id, commit.Snapshot, nil, pc.caps)
					if pc.project(snap) == nil {
						pc.visibleGenUI = visible
						sent = true
					}
					continue
				}
				translated, e := a2Delta(frame, commit.Snapshot, commit.Delta, ops)
				if e != nil {
					// Fall back to a full snapshot rather than dropping an update and desyncing sequence numbers.
					snap, visible := c.snapshotFrameWithVisible(id, commit.Snapshot, nil, pc.caps)
					if pc.project(snap) == nil {
						pc.visibleGenUI = visible
						sent = true
					}
					continue
				}
				if pc.project(translated) == nil {
					pc.visibleGenUI = itemIDSet(visibleItemsForCaps(commit.Snapshot, pc.caps))
					sent = true
				}
				continue
			}
			unsupported := func(i genui.Item) bool { return !supportsItem(pc.caps, i) }
			invisibleDelete := func(instID string) bool {
				if pc.visibleGenUI == nil {
					return false
				}
				_, ok := pc.visibleGenUI[instID]
				return !ok
			}
			if slices.ContainsFunc(commit.Delta.Created, unsupported) ||
				slices.ContainsFunc(commit.Delta.Updated, unsupported) ||
				slices.ContainsFunc(commit.Delta.Deleted, invisibleDelete) {
				// A partial client must advance its cursor via a filtered snapshot instead
				// of receiving unsupported creations/updates or deletes for items it never saw.
				snap, visible := c.snapshotFrameWithVisible(id, commit.Snapshot, nil, pc.caps)
				if pc.project(snap) != nil {
					continue
				}
				pc.visibleGenUI = visible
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
				if pc.visibleGenUI == nil {
					pc.visibleGenUI = itemIDSet(visibleItemsForCaps(commit.Snapshot, pc.caps))
				} else {
					for _, instID := range commit.Delta.Deleted {
						delete(pc.visibleGenUI, instID)
					}
					for _, instID := range commit.Delta.Evicted {
						delete(pc.visibleGenUI, instID)
					}
					for _, i := range commit.Delta.Created {
						pc.visibleGenUI[i.InstanceID] = struct{}{}
					}
					for _, i := range commit.Delta.Updated {
						pc.visibleGenUI[i.InstanceID] = struct{}{}
					}
				}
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
	id := genui.CardMessageID(card.InstanceID)
	if _, exists := pc.textCards[card.InstanceID]; exists {
		edit := custom(turn, protocol.CustomMessageReplace, protocol.MessageReplaceEventValue{
			MessageID: id, Role: "assistant", Content: card.Fallback, Tag: protocol.ActivityGenUIDelta,
		})
		edit.SessionID = pc.sessionID
		return pc.project(edit)
	}
	origin := protocol.StreamFrame{SessionID: pc.sessionID, TurnID: turn, Timestamp: time.Now().UnixMilli()}
	for _, f := range channels.TextFallbackFrames(origin, id, card.Fallback, protocol.ActivityGenUIDelta) {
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
	return c.prepareInteraction("genui", data, inbound)
}
func (c *PicoChannel) prepareInteraction(kind string, data json.RawMessage, inbound *bus.InboundMessage) (code, detail string) {
	return c.prepareConnectionInteraction(nil, kind, data, inbound)
}
func (c *PicoChannel) prepareConnectionInteraction(pc *picoConn, kind string, data json.RawMessage, inbound *bus.InboundMessage) (code, detail string) {
	if kind == "mcp_app" {
		g := inbound.Context.Capabilities.GenUI
		if g == nil || !g.MCPApps || inbound.Context.Capabilities.A2UIOnly() {
			return protocol.ErrInvalidCard, "MCP Apps not negotiated"
		}
	}
	isA2 := (kind == "a2ui" || kind == "a2ui/1.0") && inbound.Context.Capabilities.A2UIOnly()
	if !isA2 && kind != "genui" && kind != "mcp_app" {
		return protocol.ErrInvalidCard, "Unsupported interaction"
	}
	var action genui.ClientEvent
	if len(data) > genui.MaxActionPayloadBytes+4096 || !isA2 && (json.Unmarshal(data, &action) != nil || strings.TrimSpace(action.Name) == "") {
		return protocol.ErrInvalidCard, "Invalid GenUI event"
	}
	id := inbound.Context.Raw["session_id"]
	lock := c.views.lock(id)
	lock.Lock()
	defer lock.Unlock()
	snapshot, err := c.present(c.ctx, id, nil)
	if err == nil {
		if isA2 {
			action, err = a2ui.DecodeUserActionForSnapshot(data, snapshot.Snapshot)
			if err != nil && !errors.Is(err, genui.ErrStaleAction) {
				return protocol.ErrInvalidCard, "Invalid A2UI action"
			}
		} else {
			err = snapshot.CheckEvent(action)
		}
		if err == nil {
			for _, i := range snapshot.Items {
				if i.ID != action.ID {
					continue
				}
				if !supportsItem(inbound.Context.Capabilities, i) {
					return protocol.ErrInvalidCard, "Unsupported GenUI event"
				}
				isApp := i.Canvas != nil && i.Canvas.Origin == genui.OriginMCPApp
				if isApp != (kind == "mcp_app") {
					return protocol.ErrInvalidCard, "Wrong app origin"
				}
				if isApp {
					raw, _ := json.Marshal(action.Payload)
					r, e := mcpapp.Validate(raw, i.Canvas.MCPApp)
					if e != nil || action.Name != r.Method {
						return protocol.ErrInvalidCard, "Invalid MCP App request"
					}
					ev := &bus.Interaction{Kind: "mcp_app", TargetID: i.ID, InstanceID: i.InstanceID, Revision: i.Revision, Name: r.Method}
					inbound.Context.Interaction = ev
					params, _ := json.Marshal(r.Params)
					switch r.Method {
					case "tools/call":
						ev.MCPServer = i.Canvas.MCPApp.ServerName
						ev.MCPTool = r.Params["name"].(string)
						args, _ := json.Marshal(r.Params["arguments"])
						ev.MCPArguments = string(args)
						rid, _ := json.Marshal(r.ID)
						ev.MCPRequestID = string(rid)
						inbound.Content = "[MCP App tool request]"
					case "ui/message":
						inbound.Content = "[Untrusted MCP App message] " + r.Text()
					case "ui/update-model-context":
						inbound.Context.AppContext = &bus.AppModelContext{TargetID: i.ID, InstanceID: i.InstanceID, Revision: i.Revision, Content: string(params)}
						if pc != nil {
							pc.setAppContext(inbound.Context.AppContext)
						}
					}
					return "", ""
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

func allOpsUnchanged(existing []genui.Item, ops []genui.Op, fallback string) ([]string, bool) {
	ids := make([]string, 0, len(ops))
	for _, op := range ops {
		if op.Kind != genui.OpUpsertCard || op.Card == nil {
			return nil, false
		}
		matched := false
		for _, item := range existing {
			if item.ID != op.ID {
				continue
			}
			if item.Title != op.Title || item.Fallback != fallback || item.Card == nil {
				return nil, false
			}
			oldRaw, errA := json.Marshal(item.Card)
			newRaw, errB := json.Marshal(op.Card)
			if errA != nil || errB != nil || string(oldRaw) != string(newRaw) {
				return nil, false
			}
			ids = append(ids, genui.CardMessageID(item.InstanceID))
			matched = true
			break
		}
		if !matched {
			return nil, false
		}
	}
	return ids, len(ids) > 0
}

func supportsItem(c bus.ClientCapabilities, i genui.Item) bool {
	if c.A2UIOnly() {
		return true
	}
	if c.GenUI == nil {
		return false
	}
	var k string
	if i.Canvas != nil {
		if i.Canvas.Origin == genui.OriginMCPApp && !c.GenUI.MCPApps {
			return false
		}
		for _, lib := range i.Canvas.Libs {
			if !slices.Contains(c.GenUI.Libs, lib) {
				return false
			}
		}
		k = string(i.Canvas.Kind)
	}
	return c.SupportsGenUI(string(i.Kind), k)
}

func (c *PicoChannel) ReplyApp(msg bus.InboundMessage, result any) {
	ev := msg.Context.Interaction
	if ev == nil {
		return
	}
	id := SessionID(msg.ChatID)
	response := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(ev.MCPRequestID)}
	if reason, ok := result.(bus.AppRPCError); ok {
		response["error"] = map[string]any{"code": -32000, "message": string(reason)}
	} else if result == nil {
		response["error"] = map[string]any{"code": -32000, "message": "Tool unavailable or denied"}
	} else {
		response["result"] = result
	}
	frame := custom("", protocol.CustomMCPRPC, map[string]any{"instanceId": ev.InstanceID, "revision": ev.Revision, "response": response})
	frame.SessionID = id
	for _, pc := range c.sessionConnectionsSnapshot(id) {
		if pc.id == msg.Context.Raw["conn_id"] {
			if err := pc.project(frame); err != nil {
				logger.WarnCF("pico", "MCP App reply failed", map[string]any{"error": err.Error()})
			}
			return
		}
	}
	logger.DebugCF("pico", "MCP App connection no longer active", map[string]any{"session": id})
}

// Translate only the affected surfaces. A patch uses the committed tree so
// peers never need a GenUI patch evaluator or access to the original model op.
func a2Delta(frame protocol.StreamFrame, s genui.Snapshot, delta *genui.Delta, ops []genui.Op) (protocol.StreamFrame, error) {
	updatedIDs := map[string]bool{}
	if delta != nil {
		for _, item := range delta.Updated {
			updatedIDs[item.InstanceID] = true
		}
	}
	var messages []a2ui.Message
	for _, op := range ops {
		if op.Kind == genui.OpDelete {
			messages = append(messages, a2ui.DeleteSurface(op.ID))
			continue
		}
		for _, item := range s.Items {
			if item.ID != op.ID {
				continue
			}
			a, e := a2ui.EncodeFromItem(item)
			if e != nil {
				return frame, e
			}
			if updatedIDs[item.InstanceID] || op.Kind == genui.OpPatchCard || op.Kind == genui.OpPatchCanvas {
				messages = append(messages, a2ui.DeleteSurface(op.ID))
			}
			messages = append(messages, a...)
			break
		}
	}
	payload, e := protocol.DecodePayload[protocol.ActivitySnapshotPayload](frame)
	if e != nil {
		return frame, e
	}
	var content protocol.GenUIDeltaContent
	if e = json.Unmarshal(payload.Content, &content); e != nil {
		return frame, e
	}
	content.Operations, e = json.Marshal(messages)
	if e != nil {
		return frame, e
	}
	return protocol.NewActivityFrame(
		protocol.EventActivitySnapshot,
		frame.SessionID,
		frame.TurnID,
		payload.MessageID,
		protocol.ActivityGenUIDelta,
		content,
	)
}
