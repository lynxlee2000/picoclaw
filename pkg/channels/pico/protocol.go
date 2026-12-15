package pico

import (
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// Protocol message types.
const (
	// TypeMessageSend is sent from client to server.
	TypeMessageSend = protocol.TypeMessageSend
	TypeMediaSend   = protocol.TypeMediaSend
	TypeA2UIAction  = protocol.TypeA2UIAction
	TypePing        = protocol.TypePing

	// TypeMessageAck acknowledges an accepted client request.
	TypeMessageAck       = protocol.TypeMessageAck
	TypeApprovalResolved = protocol.TypeApprovalResolved
	TypeMessageCreate    = protocol.TypeMessageCreate
	TypeMessageUpdate    = protocol.TypeMessageUpdate
	TypeMessageDelete    = protocol.TypeMessageDelete
	TypeMediaCreate      = protocol.TypeMediaCreate
	TypeTypingStart      = protocol.TypeTypingStart
	TypeTypingStop       = protocol.TypeTypingStop
	TypeSessionActivity  = protocol.TypeSessionActivity
	// TypeSessionCompaction is an ephemeral per-session UI state update. The
	// payload carries PayloadKeyCompactionPhase as a channels.CompactionState
	// value ("running", "completed", or "idle").
	TypeSessionCompaction = protocol.TypeSessionCompaction
	// TypeContextUsage is an ephemeral per-session UI state update carrying a
	// "context_usage" snapshot so clients can refresh the context ring while a
	// turn is still running.
	TypeContextUsage = protocol.TypeContextUsage
	TypeError        = protocol.TypeError
	TypePong         = protocol.TypePong

	PayloadKeyClientMsgID = protocol.PayloadKeyClientMsgID
	PayloadKeyContent     = protocol.PayloadKeyContent
	PayloadKeyStream      = protocol.PayloadKeyStream
	PayloadKeyThought     = protocol.PayloadKeyThought
	PayloadKeyKind        = protocol.PayloadKeyKind
	PayloadKeyPlaceholder = protocol.PayloadKeyPlaceholder
	PayloadKeyToolCalls   = protocol.PayloadKeyToolCalls
	PayloadKeyToolCallID  = protocol.PayloadKeyToolCallID
	PayloadKeyModelName   = protocol.PayloadKeyModelName
	PayloadKeyUsage       = protocol.PayloadKeyUsage
	PayloadKeyEvent       = protocol.PayloadKeyEvent
	PayloadKeyFinal       = protocol.PayloadKeyFinal
	PayloadKeyApproval    = protocol.PayloadKeyApproval
	// PayloadKeyA2UI carries an array of A2UI server-to-client messages.
	PayloadKeyA2UI = protocol.PayloadKeyA2UI
	// PayloadKeyModelFailover carries the structured model failover details
	// (failed candidates, reasons, and the fallback that answered).
	PayloadKeyModelFailover = protocol.PayloadKeyModelFailover
	// PayloadKeyStartedAt is the epoch-millisecond start time of an active
	// typing/turn, replayed to clients that connect mid-turn.
	PayloadKeyStartedAt = protocol.PayloadKeyStartedAt
	// PayloadKeyCompactionPhase is the channels.CompactionState value on
	// TypeSessionCompaction.
	PayloadKeyCompactionPhase = protocol.PayloadKeyCompactionPhase

	MessageKindThought   = bus.KindThought
	MessageKindToolCalls = bus.KindToolCalls
	// MessageKindToolResult is the final result of a tool call. A running
	// foreground exec may also send throttled snapshots with the same
	// tool_call_id; clients replace the call output in place.
	MessageKindToolResult   = bus.KindToolResult
	MessageKindToolFeedback = bus.KindToolFeedback
	MessageKindApproval     = bus.KindApproval
	// MessageKindApprovalNotice reports the outcome of an approval reply. It is
	// UI-only: the notice belongs to the interrupted turn's activity and must
	// not be treated as a final assistant reply.
	MessageKindApprovalNotice = bus.KindApprovalNotice
	// MessageKindModelFailover reports a model candidate that failed and the
	// fallback that answered instead. It is a UI-only activity card.
	MessageKindModelFailover = bus.KindModelFailover
	// MessageKindA2UI carries declarative A2UI messages for native rendering.
	MessageKindA2UI = a2ui.PresentationType

	ApprovalKeyToken     = protocol.ApprovalKeyToken
	ApprovalKeyCommand   = protocol.ApprovalKeyCommand
	ApprovalKeyReason    = protocol.ApprovalKeyReason
	ApprovalKeyExpiresAt = protocol.ApprovalKeyExpiresAt
)

// PicoMessage is the wire format for all Pico Protocol messages.
type PicoMessage = protocol.PicoFrame

// newMessage creates a PicoMessage with the given type and payload.
func newMessage(msgType string, payload map[string]any) PicoMessage {
	return PicoMessage{
		Type:      msgType,
		Timestamp: time.Now().UnixMilli(),
		Payload:   payload,
	}
}

func isThoughtPayload(payload map[string]any) bool {
	kind, _ := payload[PayloadKeyKind].(string)
	if strings.EqualFold(strings.TrimSpace(kind), MessageKindThought) {
		return true
	}

	// Keep pico_client inbound-compatible with legacy servers that still send
	// the pre-kind boolean thought marker.
	thought, _ := payload[PayloadKeyThought].(bool)
	return thought
}

func isPresentationPayload(payload map[string]any) bool {
	kind, _ := payload[PayloadKeyKind].(string)
	k := bus.ParseMessageKind(kind)
	return isThoughtPayload(payload) || k == MessageKindA2UI || k.UIOnly()
}

func newErrorWithPayload(code, message string, extra map[string]any) PicoMessage {
	payload := map[string]any{
		"code":    code,
		"message": message,
	}
	for key, value := range extra {
		payload[key] = value
	}
	return newMessage(TypeError, payload)
}

// newError creates an error PicoMessage.
func newError(code, message string) PicoMessage {
	return newErrorWithPayload(code, message, nil)
}
