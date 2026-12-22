package pico

import (
	"context"
	"crypto/rand"
	"encoding/json"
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
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/mcpapp"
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
	var current a2ui.State
	for _, pc := range clients {
		if pc.view != nil {
			current = *pc.view
			break
		}
	}
	if out == nil {
		return transcript.Commit{State: current}, nil
	}
	if len(clients) == 0 {
		return transcript.Commit{State: current}, channels.ErrSendFailed
	}
	next, _, err := out.Apply(current)
	if err != nil {
		return transcript.Commit{State: current}, err
	}
	for _, pc := range clients {
		pc.view = &next
	}
	return transcript.Commit{State: next}, nil
}

func (c *PicoChannel) connectChat(conn *websocket.Conn, id string, limit int, client protocol.ClientCapabilities) (*picoConn, error) {
	agent := protocol.DefaultAgentCapabilities(config.GetVersion(), c.config.Streaming.Enabled)
	caps := protocol.NegotiateCapabilities(client, agent)
	lock := c.views.lock(id)
	lock.Lock()
	defer lock.Unlock()
	hello := protocol.ServerHelloPayload{
		ProtocolVersion:        protocol.StreamProtocolVersion,
		AgentCapabilities:      agent,
		NegotiatedCapabilities: caps,
	}
	frames := make([]protocol.StreamFrame, 1)
	textSurfaces := map[string]string{}
	var current transcript.Commit
	visible := map[string]string{}
	if id != allSessionsSessionID {
		var err error
		current, err = c.present(c.ctx, id, nil)
		if err != nil {
			frames = append(frames, rejected("", protocol.ErrCardsUnavailable, "Cannot load surfaces"))
		} else {
			active := []string{}
			hello.ActiveSurfaceIDs = &active
			for _, surface := range current.Surfaces {
				if !supported(caps, surface) {
					textSurfaces[surface.SurfaceID] = surface.Revision
					continue
				}
				f, e := surfaceFrame(id, "", surface, c.messageIDs.pendingFor(id, surface.SurfaceID, surface.Revision)...)
				if e != nil {
					return nil, e
				}
				frames = append(frames, f)
				visible[surface.SurfaceID] = surface.Revision
				active = append(active, surface.SurfaceID)
			}
		}
	}
	frames[0] = protocol.MustStreamFrame(protocol.FrameServerHello, id, "", hello)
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
		pc.visible, pc.textSurfaces = visible, textSurfaces
		if c.views.storage == nil {
			pc.view = &current.State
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

	if err != nil {
		return
	}
	for _, pc := range clients {
		pc.clearAppContexts()
		_ = pc.syncSurfaces(current.State, "")
	}
}
func supported(caps bus.ClientCapabilities, s a2ui.Surface) bool {
	for _, id := range s.CatalogIDs() {
		if !caps.SupportsCatalog(id) {
			return false
		}
	}
	return true
}
func surfaceFrame(session, turn string, s a2ui.Surface, pending ...string) (protocol.StreamFrame, error) {
	return protocol.NewActivityFrame(protocol.EventActivitySnapshot, session, turn, a2ui.MessageID(s.SurfaceID), protocol.ActivityA2UISurface, protocol.A2UISurfaceContent{Versions: s.Versions, PendingActions: pending, Operations: s.Messages, Revision: s.Revision, Fallback: s.Fallback})
}
func (pc *picoConn) syncSurfaces(state a2ui.State, turn string) error {
	if pc.visible == nil {
		pc.visible = map[string]string{}
	}
	if pc.textSurfaces == nil {
		pc.textSurfaces = map[string]string{}
	}
	for id := range pc.visible {
		s, ok := state.Find(id)
		if ok && supported(pc.caps, s) {
			continue
		}
		raw, _ := json.Marshal(map[string]any{"version": "1.0", "deleteSurface": map[string]string{"surfaceId": id}})
		f, e := surfaceFrame(pc.sessionID, turn, a2ui.Surface{SurfaceID: id, Messages: []a2ui.Message{raw}, Revision: rand.Text()})
		if e != nil {
			return e
		}
		if e = pc.project(f); e != nil {
			return e
		}
		delete(pc.visible, id)
	}
	for id := range pc.textSurfaces {
		s, ok := state.Find(id)
		if ok && !supported(pc.caps, s) {
			continue
		}
		if e := pc.retractSurface(id); e != nil {
			return e
		}
		delete(pc.textSurfaces, id)
	}
	for _, s := range state.Surfaces {
		id := s.SurfaceID
		if pc.visible[id] == s.Revision || pc.textSurfaces[id] == s.Revision {
			continue
		}
		if supported(pc.caps, s) {
			f, e := surfaceFrame(pc.sessionID, turn, s)
			if e != nil {
				return e
			}
			if e = pc.project(f); e != nil {
				return e
			}
			pc.visible[id] = s.Revision
		} else if s.Fallback != "" {
			if e := pc.textSurface(turn, s); e != nil {
				return e
			}
			pc.textSurfaces[id] = s.Revision
		}
	}
	return nil
}
func (c *PicoChannel) sendA2UI(ctx context.Context, msg bus.OutboundMessage) ([]string, error) {
	id := SessionID(msg.ChatID)
	if id == "" || id == allSessionsSessionID {
		return nil, channels.ErrSendFailed
	}
	lock := c.views.lock(id)
	lock.Lock()
	defer lock.Unlock()

	batch, ok := msg.Presentation.(*a2ui.Delivery)
	if !ok || batch == nil {
		return nil, fmt.Errorf("%w: missing presentation", channels.ErrSendFailed)
	}
	out := transcript.Output{
		ID: rand.Text(), TurnID: msg.Context.UserRecordID, Text: msg.Content, CreatedAt: time.Now().UTC(),
		Messages: batch.Messages, MCP: batch.MCP, Fallback: msg.Content,
	}
	next, err := c.present(ctx, id, &out)
	if err != nil {
		return nil, fmt.Errorf("%w: commit surface: %w", channels.ErrSendFailed, err)
	}
	if len(batch.Messages) == 0 {
		err = c.sendFrames(id, messageFrames(out.TurnID, out.ID, "", out.Text, false, true, true, true, protocol.TextMessageEndPayload{}))
		if err != nil && c.views.storage == nil {
			return nil, err
		}
	} else {
		delivered := false
		for _, pc := range c.sessionConnectionsSnapshot(id) {
			pc.pruneAppContexts(func(a *bus.AppModelContext) bool {
				s, ok := next.Find(a.SurfaceID)
				return ok && s.Revision == a.Revision
			})
			if err = pc.syncSurfaces(next.State, out.TurnID); err == nil {
				delivered = true
			}
		}
		if !delivered && c.views.storage == nil {
			return nil, channels.ErrSendFailed
		}
	}
	return []string{out.ID}, nil
}
func (pc *picoConn) retractSurface(id string) error {
	f := custom("", protocol.CustomMessageRetract, protocol.MessageRetractEventValue{MessageID: a2ui.MessageID(id)})
	f.SessionID = pc.sessionID
	return pc.project(f)
}

func (pc *picoConn) textSurface(turn string, surface a2ui.Surface) error {
	id := a2ui.MessageID(surface.SurfaceID)
	if _, exists := pc.textSurfaces[surface.SurfaceID]; exists {
		edit := custom(turn, protocol.CustomMessageReplace, protocol.MessageReplaceEventValue{
			MessageID: id, Role: "assistant", Content: surface.Fallback, Tag: protocol.ActivityA2UISurface,
		})
		edit.SessionID = pc.sessionID
		return pc.project(edit)
	}
	origin := protocol.StreamFrame{SessionID: pc.sessionID, TurnID: turn, Timestamp: time.Now().UnixMilli()}
	for _, f := range channels.TextFallbackFrames(origin, id, surface.Fallback, protocol.ActivityA2UISurface) {
		if err := pc.project(f); err != nil {
			return err
		}
	}
	return nil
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
	s, ok := view.Find(interaction.SurfaceID)
	return ok && s.Revision == interaction.Revision, nil
}
func (c *PicoChannel) prepareConnectionInteraction(pc *picoConn, request protocol.InteractionSubmitPayload, inbound *bus.InboundMessage) (string, string) {
	if request.Kind != "a2ui" || request.Revision == "" {
		return protocol.ErrInvalidCard, "Expected an A2UI action"
	}
	action, e := a2ui.ValidateAction(request.Event)
	if e != nil {
		return protocol.ErrInvalidCard, "Invalid A2UI action"
	}
	id := pc.sessionID
	lock := c.views.lock(id)
	lock.Lock()
	defer lock.Unlock()
	current, e := c.present(c.ctx, id, nil)
	if e != nil {
		return protocol.ErrCardsUnavailable, "Cannot load surface"
	}
	surfaceID := action["surfaceId"].(string)
	s, ok := current.Find(surfaceID)
	if !ok || s.Revision != request.Revision || pc.visible[surfaceID] != s.Revision || !supported(pc.caps, s) {
		return protocol.ErrStaleAction, "This interaction has expired"
	}
	name := action["name"].(string)
	source := action["sourceComponentId"].(string)
	when, e := time.Parse(time.RFC3339Nano, action["timestamp"].(string))
	if e != nil || time.Since(when) > 15*time.Minute || time.Until(when) > 5*time.Minute {
		return protocol.ErrStaleAction, "Action timestamp expired"
	}
	for _, component := range s.Components() {
		if component["id"] != source {
			continue
		}
		catalog, _ := component["@catalogId"].(string)
		if catalog == "" {
			catalog = s.CatalogID
		}
		if cid, exists := action["catalogId"]; exists && cid != catalog {
			break
		}
		ev := &bus.Interaction{TargetID: source, SurfaceID: surfaceID, Revision: s.Revision, Name: name}
		values, _ := json.Marshal(action["context"])
		if component["component"] == "McpApp" {
			if s.MCP == nil {
				break
			}
			if name == "ui/update-model-context" || name == "ui/message" {
				wire, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": request.ClientMessageID, "method": name, "params": action["context"]})
				r, err := mcpapp.Validate(wire, s.MCP)
				if err != nil {
					break
				}
				if name == "ui/update-model-context" {
					pc.setAppContext(&bus.AppModelContext{SurfaceID: surfaceID, TargetID: source, Revision: s.Revision, Content: string(values)})
				} else {
					inbound.Content = "[Untrusted MCP App message] " + r.Text()
				}
				inbound.Context.Interaction = ev
				return "", ""
			}
			declared, _ := component["allowedTools"].([]any)
			if !slices.Contains(s.MCP.AllowedTools, name) || !slices.Contains(declared, any(name)) {
				break
			}
			args, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": request.ClientMessageID, "method": "tools/call", "params": map[string]any{"name": name, "arguments": action["context"]}})
			if _, err := mcpapp.Validate(args, s.MCP); err != nil {
				break
			}
			// Both hosts wait 360s. Include queueing and human approval in
			// the request budget and leave time for the terminal response.
			ev.MCPDeadline = time.Now().Add(350 * time.Second)
			ev.MCPServer = s.MCP.Server
			ev.MCPTool = name
			ev.MCPArguments = string(values)
			ev.MCPRequestID = request.ClientMessageID
			inbound.Content = "[MCP App tool request]"
		} else {
			if !declaresAction(component, s, name) {
				break
			}
			inbound.Content = fmt.Sprintf("[A2UI] surface=%q source=%q event=%q context=%s", surfaceID, source, name, values)
			if text, ok := action["userMessage"].(string); ok && text != "" {
				inbound.Content += fmt.Sprintf("\nUser message: %q", text)
			}
		}
		inbound.Context.Interaction = ev
		return "", ""
	}
	return protocol.ErrInvalidCard, "Unrecognized surface action"
}
func (c *PicoChannel) ReplyApp(msg bus.InboundMessage, result any) {
	ev := msg.Context.Interaction
	if ev == nil {
		return
	}
	id := SessionID(msg.ChatID)
	response := map[string]any{"jsonrpc": "2.0", "id": ev.MCPRequestID}
	if reason, ok := result.(bus.AppRPCError); ok {
		response["error"] = map[string]any{"code": -32000, "message": string(reason)}
	} else if result == nil {
		response["error"] = map[string]any{"code": -32000, "message": "Tool unavailable or denied"}
	} else {
		response["result"] = result
	}
	frame := custom("", protocol.CustomMCPRPC, map[string]any{"requestId": ev.MCPRequestID, "response": response})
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

// Item actions use the parent component as their source. Only inspect the
// server's committed item collection, never a list supplied by the client.
func declaresAction(component a2ui.Component, s a2ui.Surface, name string) bool {
	if strings.TrimSpace(name) == "" {
		return false
	}
	match := func(c a2ui.Component) bool {
		handler, _ := c["action"].(map[string]any)
		event, _ := handler["event"].(map[string]any)
		return event["name"] == name
	}
	if match(component) {
		return true
	}
	var items any
	switch component["component"] {
	case "MediaList":
		items = component["items"]
	case "Comparison":
		items = component["columns"]
	default:
		return false
	}
	if binding, ok := items.(map[string]any); ok {
		if path, ok := binding["@path"].(string); ok {
			items = a2ui.Resolve(s.DataModel(), path)
		}
	}
	rows, _ := items.([]any)
	for _, row := range rows {
		if item, ok := row.(map[string]any); ok && match(item) {
			return true
		}
	}
	return false
}
