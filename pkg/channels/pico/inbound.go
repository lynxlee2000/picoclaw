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
func (c *PicoChannel) handleMessageSend(pc *picoConn, msg PicoMessage) {
	reject := func(code, detail string) {
		pc.writeJSON(newErrorWithPayload(code, detail, map[string]any{"request_id": msg.ID}))
	}
	if pc.sessionID == allSessionsSessionID {
		reject("read_only", "all-sessions connections are read-only")
		return
	}
	sessionID := msg.SessionID
	if sessionID == "" {
		sessionID = pc.sessionID
	}
	clientID, _ := msg.Payload[PayloadKeyClientMsgID].(string)
	explicitID := clientID != ""
	if !explicitID {
		clientID = msg.ID
	}
	if msg.Type == TypeA2UIAction && clientID == "" {
		reject(protocol.ErrInvalidCard, "Card actions require a request ID")
		return
	}
	msg.ID = clientID
	if sessionID == allSessionsSessionID || len(sessionID) > 256 || len(clientID) > 256 ||
		(msg.Type == TypeA2UIAction && sessionID != pc.sessionID) {
		reject("invalid_message", "invalid session or message ID")
		return
	}
	ack := func(entry *messageReceipt, duplicate bool) {
		inputID, _ := recordIDs(clientID)
		frame := newMessage(TypeMessageAck, map[string]any{
			PayloadKeyClientMsgID: clientID, "user_record_id": inputID, "deduplicated": duplicate,
		})
		if entry.admission.Control != "" {
			frame.Payload["control"] = entry.admission.Control
		}
		frame.ID, frame.SessionID = msg.ID, sessionID
		pc.writeJSON(frame)
	}
	var receipt *messageReceipt
	if clientID != "" {
		entry, duplicate := c.messageIDs.reserve(sessionID, clientID, msg.Type == TypeA2UIAction)
		if entry == nil {
			reject("busy", "too many outstanding messages")
			return
		}
		if duplicate {
			select {
			case <-entry.done:
				if entry.accepted {
					ack(entry, true)
					if msg.Type == TypeA2UIAction &&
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
				if msg.Type == TypeA2UIAction {
					c.finishAction(sessionID, clientID, entry)
				}
				return
			}
		}
	}

	if code, detail := c.publishRequest(pc, msg, sessionID, receipt); code != "" {
		reject(code, detail)
		return
	}
	if receipt != nil {
		receipt.accepted = true
	}
	if explicitID {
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

func (c *PicoChannel) publishRequest(pc *picoConn, msg PicoMessage, sessionID string, receipt *messageReceipt) (code, detail string) {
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
	if pc.viewSubscribed && pc.sessionID == sessionID {
		inbound.Context.Capabilities = bus.NativeCards
	}
	if !c.IsAllowedSender(inbound.Sender) {
		return "delivery_failed", "message was not accepted"
	}
	if raw, present := msg.Payload[PayloadKeyStream]; present {
		stream, ok := raw.(bool)
		if !ok {
			return "invalid_message", "stream must be a boolean"
		}
		inbound.Context.Stream = &stream
	}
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
	if msg.Type == TypeA2UIAction {
		if !pc.viewSubscribed {
			return protocol.ErrInvalidCard, "Card actions require a subscribed connection"
		}
		code, detail = c.prepareAction(msg.Payload, &inbound)
	} else {
		code, detail = c.prepareChat(msg.Payload, &inbound)
	}
	if code != "" {
		return code, detail
	}
	accepted, err := c.HandleInboundMessage(c.ctx, inbound.Context.ChatID, inbound)
	if err != nil || !accepted {
		return "delivery_failed", "message was not accepted"
	}
	return "", ""
}

func (c *PicoChannel) prepareChat(payload map[string]any, inbound *bus.InboundMessage) (code, detail string) {
	content, _ := payload[PayloadKeyContent].(string)
	media, err := parseInlineImageMedia(payload)
	if err != nil {
		return "invalid_media", err.Error()
	}
	audio, err := parseInlineAudioAttachments(payload["attachments"])
	if err != nil {
		return "invalid_media", err.Error()
	}
	uploads, err := picoAttachmentsToStore(payload["attachments"], media)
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
