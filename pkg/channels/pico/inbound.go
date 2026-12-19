package pico

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/identity"
	"github.com/sipeed/picoclaw/pkg/providers/protocoltypes"
)

func (c *PicoChannel) SetRequestLookup(lookup channels.RequestLookup) { c.requestLookup = lookup }

// Chat, media and card actions share one delivery contract. A retry is
// acknowledged before interpreting its payload: the first delivery may already
// have replaced the card or saved the files.
func (c *PicoChannel) handleMessageSend(pc *picoConn, msg protocol.StreamFrame) {
	reject := func(code, detail string) {
		pc.writeJSON(rejected(msg.ID, code, detail))
	}
	// Read only the receipt identity before deduplication. A retry need not
	// resubmit a still-valid attachment or action.
	identity, err := protocol.DecodePayload[struct {
		ClientMessageID string `json:"client_msg_id"`
	}](msg)
	if err != nil {
		reject("invalid_message", "invalid input payload")
		return
	}
	clientID := identity.ClientMessageID
	explicitID := clientID != ""
	if !explicitID {
		clientID = msg.ID
	}
	if msg.Type == protocol.FrameInteractionSubmit && clientID == "" {
		reject(protocol.ErrInvalidCard, "Card actions require a request ID")
		return
	}
	msg.ID = clientID
	if pc.sessionID == allSessionsSessionID {
		reject("read_only", "all-sessions connections are read-only")
		return
	}
	sessionID := msg.SessionID
	if sessionID == "" {
		sessionID = pc.sessionID
	}
	if sessionID == allSessionsSessionID || len(sessionID) > 256 || len(clientID) > 256 ||
		(msg.Type == protocol.FrameInteractionSubmit && sessionID != pc.sessionID) {
		reject("invalid_message", "invalid session or message ID")
		return
	}
	ack := func(entry *messageReceipt, duplicate bool) {
		inputID, _ := recordIDs(clientID)
		frame := protocol.MustStreamFrame(protocol.FrameInputAck, sessionID, "", protocol.InputAckPayload{
			ClientMessageID: clientID,
			UserRecordID:    inputID,
			Deduplicated:    duplicate,
			Control:         entry.admission.Control,
		})
		frame.ID, frame.SessionID = msg.ID, sessionID
		pc.writeJSON(frame)
	}
	var receipt *messageReceipt
	if clientID != "" {
		entry, duplicate := c.messageIDs.reserve(sessionID, clientID, msg.Type == protocol.FrameInteractionSubmit)
		if entry == nil {
			reject("busy", "too many outstanding messages")
			return
		}
		if duplicate {
			select {
			case <-entry.done:
				if entry.accepted {
					ack(entry, true)
					if msg.Type == protocol.FrameInteractionSubmit &&
						!slices.Contains(c.messageIDs.pendingActions(sessionID), clientID) {
						pc.writeJSON(actionDoneFrame(sessionID, clientID))
					}
				} else {
					reject("delivery_failed", "message was not accepted")
				}
			case <-c.ctx.Done():
			}
			return
		}
		defer c.finishReceipt(sessionID, clientID, entry)
		receipt = entry
		if c.requestLookup != nil {
			seen, err := c.requestLookup(c.ctx, SessionMessageFor(c.Name(), sessionID, clientID))
			if err != nil {
				reject("receipt_unavailable", "could not verify the previous delivery")
				return
			}
			if seen {
				entry.accepted = true
				ack(entry, true)
				if msg.Type == protocol.FrameInteractionSubmit {
					c.finishAction(sessionID, clientID, entry)
				}
				return
			}
		}
	}

	var input protocol.InputSendPayload
	var action protocol.InteractionSubmitPayload
	if msg.Type == protocol.FrameInteractionSubmit {
		action, err = protocol.DecodePayload[protocol.InteractionSubmitPayload](msg)
		input.Stream = action.Stream
	} else {
		input, err = protocol.DecodePayload[protocol.InputSendPayload](msg)
	}
	if err != nil {
		reject("invalid_message", "invalid input payload")
		return
	}
	if code, detail := c.publishRequest(pc, msg, sessionID, receipt, input, action); code != "" {
		reject(code, detail)
		return
	}
	if receipt != nil {
		receipt.accepted = true
	}
	if explicitID || msg.Type == protocol.FrameInteractionSubmit {
		ack(receipt, false)
	}

}

// SessionMessage supplies the same identity for incoming messages, saved
// views and administrative lookups. A client may only own the msg- namespace.
func SessionMessage(sessionID, messageID string) bus.InboundMessage {
	return SessionMessageFor(config.ChannelPico, sessionID, messageID)
}

// ConfiguredSessionMessage is the inbound identity used by administrative
// requests and offline clients that don't have an open channel instance.
func ConfiguredSessionMessage(cfg *config.Config, sessionID string) bus.InboundMessage {
	return SessionMessageFor(cfg.Channels.InstanceName(config.ChannelPico), sessionID, "")
}

// SessionMessageFor keeps the configured channel name in routing and the
// transport's stable platform identity in sender and chat addresses.
func SessionMessageFor(channel, sessionID, messageID string) bus.InboundMessage {
	const senderID = "pico-user"
	msg := bus.InboundMessage{
		Sender: bus.SenderInfo{
			Platform:    "pico",
			PlatformID:  senderID,
			CanonicalID: identity.BuildCanonicalID("pico", senderID),
		},
		Context: bus.InboundContext{
			Channel: channel, ChatID: "pico:" + sessionID, ChatType: "direct", SenderID: senderID, MessageID: messageID,
		},
	}
	msg.Context.UserRecordID, msg.Context.ReplyRecordID = recordIDs(messageID)
	return bus.NormalizeInboundMessage(msg)
}

// Only the msg- namespace is safe to use verbatim in the journal. Other
// client IDs could collide with a reply or a display part.
func recordIDs(id string) (string, string) {
	if id == "" {
		return "", ""
	}
	if strings.Contains(id, ":") {
		sum := sha256.Sum256([]byte(id))
		id = "id:" + hex.EncodeToString(sum[:16])
	}
	if strings.HasPrefix(id, "msg-") {
		return id, "reply:" + id
	}
	return "input:" + id, "reply:" + id
}

func (c *PicoChannel) publishRequest(pc *picoConn, msg protocol.StreamFrame, sessionID string, receipt *messageReceipt, input protocol.InputSendPayload, action protocol.InteractionSubmitPayload) (code, detail string) {
	// Anonymous sends still need one identity for the journal and live turn.
	if msg.ID == "" {
		msg.ID = rand.Text()
	}
	inbound := SessionMessageFor(c.Name(), sessionID, msg.ID)
	if receipt != nil {
		inbound.Receipt = &receipt.admission
	}
	inbound.Context.Raw = map[string]string{"platform": "pico", "session_id": sessionID, "conn_id": pc.id}
	// An explicit empty list distinguishes new plain text from pre-attachment history.
	inbound.Attachments = []protocoltypes.Attachment{}
	inbound.Context.Capabilities = pc.caps.Clone()
	if sessionID != pc.sessionID {
		inbound.Context.Capabilities = inbound.Context.Capabilities.WithoutGenUI()
	}
	if !c.IsAllowedSender(inbound.Sender) {
		return "delivery_failed", "message was not accepted"
	}
	stream := pc.caps.Streaming && (input.Stream == nil || *input.Stream)
	inbound.Context.Stream = &stream
	accepted := false
	defer func() {
		if accepted {
			return
		}
		// Every attempt owns a fresh scope, even for a retry of the same ID.
		if store := c.GetMediaStore(); store != nil && inbound.MediaScope != "" {
			_ = store.ReleaseAll(inbound.MediaScope)
		}
		for _, file := range inbound.Attachments {
			_ = os.Remove(file.Ref)
			_ = os.Remove(filepath.Dir(file.Ref))
		}
	}()
	if msg.Type == protocol.FrameInteractionSubmit {
		if !pc.caps.HasGenUI() {
			return protocol.ErrInvalidCard, "Card actions require a subscribed connection"
		}
		code, detail = c.prepareConnectionInteraction(pc, action.Kind, action.Event, &inbound)
	} else {
		code, detail = c.prepareChat(input, &inbound)
	}
	if code != "" {
		return code, detail
	}
	if ev := inbound.Context.Interaction; ev != nil && ev.Kind == "mcp_app" && ev.Name != "tools/call" && ev.Name != "ui/message" {
		c.FinishInteraction(inbound.ChatID, msg.ID)
		return "", ""
	}
	// Only attach and consume ephemeral MCP App model context for real user/app
	// turns, not control replies (/stop, approve, deny) that never invoke an LLM.
	if pc.sessionID == sessionID && !isControlReply(inbound.Content, inbound.Context.Interaction) {
		var instanceID string
		if ev := inbound.Context.Interaction; ev != nil {
			if ev.MCPServer == "" {
				instanceID = ev.InstanceID
			} else {
				instanceID = "\x00skip"
			}
		}
		if instanceID != "\x00skip" {
			if a := pc.peekAppContext(instanceID); a != nil {
				if ev := inbound.Context.Interaction; ev == nil || (ev.InstanceID == a.InstanceID && ev.Revision == a.Revision) {
					inbound.Context.AppContext = a
				}
			}
		}
	}
	accepted, err := c.HandleInboundMessage(c.ctx, inbound.Context.ChatID, inbound)
	if accepted && err == nil && inbound.Context.AppContext != nil {
		pc.consumeAppContext(inbound.Context.AppContext)
	}
	if err != nil || !accepted {
		if ev := inbound.Context.Interaction; ev != nil && ev.MCPServer != "" {
			c.ReplyApp(inbound, bus.AppRPCError("Tool request was not accepted"))
		}
		return "delivery_failed", "message was not accepted"
	}
	return "", ""
}

func isControlReply(content string, interaction *bus.Interaction) bool {
	if interaction != nil {
		return false
	}
	trimmed := strings.TrimSpace(content)
	if strings.HasPrefix(trimmed, "/") {
		return true
	}
	switch strings.ToLower(trimmed) {
	case "approve", "deny", "yes", "no":
		return true
	}
	return false
}

func (c *PicoChannel) prepareChat(input protocol.InputSendPayload, inbound *bus.InboundMessage) (code, detail string) {
	content := input.Content
	media, audio, uploads, err := parseAttachments(input.Attachments)
	if err != nil {
		return "invalid_media", err.Error()
	}
	// Voice notes use the media store for transcription. Durable uploads use
	// structured references. Channels without a workspace retain inline media.
	if strings.TrimSpace(c.workspace) != "" {
		files, err := c.storeInlineAttachments(uploads)
		if err != nil {
			return "upload_failed", err.Error()
		}
		if len(files) > 0 {
			media = nil
			inbound.Attachments = files
		}
	}
	if len(audio) != 0 {
		inbound.MediaScope = channels.BuildMediaScope(c.Name(), inbound.Context.ChatID, "")
		audioMedia, err := c.storeInlineAudioAttachments(inbound.MediaScope, audio)
		if err != nil {
			return "upload_failed", err.Error()
		}
		media = append(media, audioMedia...)
	}
	inbound.Content = appendAudioAnnotations(content, audio)
	inbound.Media = media
	if strings.TrimSpace(inbound.Content) == "" && len(inbound.Media) == 0 && len(inbound.Attachments) == 0 {
		return "empty_content", "message content is empty"
	}
	return "", ""
}
