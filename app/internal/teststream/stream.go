// Package teststream provides strongly typed AG-UI StreamFrame builders for app tests.
package teststream

import (
	"encoding/json"
	"time"

	"github.com/gorilla/websocket"

	p "github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func Welcome(ws *websocket.Conn) bool {
	var f p.StreamFrame
	if ws.ReadJSON(&f) != nil || f.Type != p.FrameClientHello {
		return false
	}
	hello, e := p.DecodePayload[p.ClientHelloPayload](f)
	if e != nil || hello.ProtocolVersion != p.StreamProtocolVersion || !hello.Capabilities.HasA2UI() {
		return false
	}
	return ws.WriteJSON(p.MustStreamFrame(p.FrameServerHello, f.SessionID, "", p.ServerHelloPayload{
		ProtocolVersion:        p.StreamProtocolVersion,
		NegotiatedCapabilities: hello.Capabilities,
		AgentCapabilities:      p.DefaultAgentCapabilities("", true),
	})) == nil
}

func Input(f p.StreamFrame) p.InputSendPayload {
	v, _ := p.DecodePayload[p.InputSendPayload](f)
	return v
}

func Action(f p.StreamFrame) p.InteractionSubmitPayload {
	v, _ := p.DecodePayload[p.InteractionSubmitPayload](f)
	return v
}

func Ack(f p.StreamFrame) p.InputAckPayload {
	v, _ := p.DecodePayload[p.InputAckPayload](f)
	return v
}

func Apply(s interface{ ApplyStreamFrame(p.StreamFrame) }, frames ...p.StreamFrame) {
	for _, f := range frames {
		s.ApplyStreamFrame(f)
	}
}

func Send(ws *websocket.Conn, frames ...p.StreamFrame) error {
	for _, f := range frames {
		if err := ws.WriteJSON(f); err != nil {
			return err
		}
	}
	return nil
}

func At(ts time.Time, frames ...p.StreamFrame) []p.StreamFrame {
	ms := ts.UnixMilli()
	for i := range frames {
		frames[i].Timestamp = ms
	}
	return frames
}

func AtMS(ms int64, frames ...p.StreamFrame) []p.StreamFrame {
	for i := range frames {
		frames[i].Timestamp = ms
	}
	return frames
}

func InSession(sessionID string, frames ...p.StreamFrame) []p.StreamFrame {
	for i := range frames {
		frames[i].SessionID = sessionID
	}
	return frames
}

func InTurn(turnID string, frames ...p.StreamFrame) []p.StreamFrame {
	for i := range frames {
		frames[i].TurnID = turnID
	}
	return frames
}

func RunStarted(turnID string, startedAt time.Time) p.StreamFrame {
	return p.MustStreamFrame(p.EventRunStarted, "", turnID, p.RunStartedPayload{
		RunID:     turnID,
		StartedAt: p.EventTime{Time: startedAt},
	})
}

func RunFinished(turnID string, status p.TurnStatus, elapsedMS int64, cancelled ...string) p.StreamFrame {
	return p.MustStreamFrame(p.EventRunFinished, "", turnID, p.RunFinishedPayload{
		RunID:             turnID,
		Status:            status,
		ElapsedMS:         elapsedMS,
		CancelledInputIDs: cancelled,
	})
}

func InputAck(id, control string) p.StreamFrame {
	f := p.MustStreamFrame(p.FrameInputAck, "", "", p.InputAckPayload{
		ClientMessageID: id,
		Control:         control,
	})
	f.ID = id
	return f
}

func InputRejected(reqID, code, msg string) p.StreamFrame {
	return p.MustStreamFrame(p.FrameInputRejected, "", "", p.InputRejectedPayload{
		RequestID: reqID,
		Code:      code,
		Message:   msg,
	})
}

func InputCancelled(ids ...string) p.StreamFrame {
	return p.MustStreamFrame(p.FrameInputCancelled, "", "", p.InputCancelledPayload{
		CancelledInputIDs: ids,
	})
}

func InteractionDone(reqID string) p.StreamFrame {
	return p.MustStreamFrame(p.FrameInteractionDone, "", "", p.InteractionDonePayload{
		RequestID: reqID,
	})
}

func SessionCleared(reqID string) p.StreamFrame {
	return p.MustStreamFrame(p.FrameSessionCleared, "", "", p.SessionClearedPayload{
		RequestID: reqID,
	})
}

func TextStart(turnID string, payload p.TextMessageStartPayload) p.StreamFrame {
	return p.MustStreamFrame(p.EventTextMessageStart, "", turnID, payload)
}

func TextContent(turnID, id, delta string, snapshot bool) p.StreamFrame {
	return p.MustStreamFrame(p.EventTextMessageContent, "", turnID, p.TextMessageContentPayload{
		MessageID: id,
		Delta:     delta,
		Snapshot:  snapshot,
	})
}

func TextEnd(turnID string, payload p.TextMessageEndPayload) p.StreamFrame {
	return p.MustStreamFrame(p.EventTextMessageEnd, "", turnID, payload)
}

func AssistantText(turnID, id, content string, final bool) []p.StreamFrame {
	frames := []p.StreamFrame{
		TextStart(turnID, p.TextMessageStartPayload{MessageID: id, Role: "assistant"}),
		TextContent(turnID, id, content, true),
	}
	if final {
		frames = append(frames, TextEnd(turnID, p.TextMessageEndPayload{MessageID: id, Final: true}))
	}
	return frames
}

func UserText(turnID, id, content string) []p.StreamFrame {
	return []p.StreamFrame{
		TextStart(turnID, p.TextMessageStartPayload{MessageID: id, Role: "user"}),
		TextContent(turnID, id, content, true),
	}
}

func Thought(turnID, id, content string, done bool) []p.StreamFrame {
	frames := []p.StreamFrame{
		p.MustStreamFrame(p.EventReasoningMessageContent, "", turnID, p.ReasoningMessageContentPayload{
			MessageID: id,
			Delta:     content,
			Snapshot:  true,
		}),
	}
	if done {
		frames = append(frames, ThoughtEnd(turnID, id, "done"))
	}
	return frames
}

func ThoughtEnd(turnID, id, state string) p.StreamFrame {
	if state == "" {
		state = "done"
	}
	return p.MustStreamFrame(p.EventReasoningMessageEnd, "", turnID, p.ReasoningMessageEndPayload{
		MessageID: id,
		State:     state,
	})
}

func ToolCall(turnID, batchID string, pos int, callID, name, args, explanation string) []p.StreamFrame {
	return []p.StreamFrame{
		p.MustStreamFrame(p.EventToolCallStart, "", turnID, p.ToolCallStartPayload{
			BatchID:      batchID,
			ToolCallID:   callID,
			ToolCallName: name,
			Position:     pos,
			Explanation:  explanation,
		}),
		p.MustStreamFrame(p.EventToolCallArgs, "", turnID, p.ToolCallArgsPayload{
			BatchID:    batchID,
			ToolCallID: callID,
			Position:   pos,
			Delta:      args,
		}),
	}
}

func ToolOutput(turnID, msgID, batchID, callID, output string) p.StreamFrame {
	f, err := p.NewActivityFrame(p.EventActivityDelta, "", turnID, msgID, p.ActivityToolOutput, p.ToolOutputActivityContent{
		BatchID:    batchID,
		ToolCallID: callID,
		Content:    output,
		State:      "run",
	})
	if err != nil {
		panic(err)
	}
	return f
}

func ToolResult(turnID, msgID, batchID, callID, output, state, filePath string) p.StreamFrame {
	return p.MustStreamFrame(p.EventToolCallResult, "", turnID, p.ToolCallResultPayload{
		MessageID:  msgID,
		BatchID:    batchID,
		ToolCallID: callID,
		Content:    output,
		State:      state,
		FilePath:   filePath,
	})
}

func ToolFeedback(turnID, id, text, state string) p.StreamFrame {
	if state == "" {
		state = "run"
	}
	f, err := p.NewActivityFrame(p.EventActivitySnapshot, "", turnID, id, p.ActivityToolFeedback, p.ToolFeedbackActivityContent{
		Text:  text,
		State: state,
	})
	if err != nil {
		panic(err)
	}
	return f
}

func Approval(turnID, id string, content p.ApprovalActivityContent) p.StreamFrame {
	f, err := p.NewActivityFrame(p.EventActivitySnapshot, "", turnID, id, p.ActivityApproval, content)
	if err != nil {
		panic(err)
	}
	return f
}

func ApprovalDelta(turnID, id string, content p.ApprovalActivityContent) p.StreamFrame {
	f, err := p.NewActivityFrame(p.EventActivityDelta, "", turnID, id, p.ActivityApproval, content)
	if err != nil {
		panic(err)
	}
	return f
}

func A2UISnapshot(snapshot any, pending ...string) p.StreamFrame {
	raw, err := json.Marshal(snapshot)
	if err != nil {
		panic(err)
	}
	f, err := p.NewActivityFrame(p.EventActivitySnapshot, "", "", "", p.ActivityA2UISurface, p.A2UISurfaceSnapshotContent{
		Snapshot:       raw,
		PendingActions: pending,
	})
	if err != nil {
		panic(err)
	}
	return f
}

func A2UIDelta(turnID, id, epoch string, seq uint64, ops any, fallback string) p.StreamFrame {
	return A2UIDeltaWithPreview(turnID, id, epoch, seq, ops, fallback, "")
}

func A2UIDeltaWithPreview(turnID, id, epoch string, seq uint64, ops any, fallback, previewID string) p.StreamFrame {
	raw, err := json.Marshal(ops)
	if err != nil {
		panic(err)
	}
	f, err := p.NewActivityFrame(p.EventActivityDelta, "", turnID, id, p.ActivityA2UISurface, p.A2UISurfaceDeltaContent{
		Epoch:      epoch,
		Sequence:   seq,
		Operations: raw,
		Fallback:   fallback,
		PreviewID:  previewID,
	})
	if err != nil {
		panic(err)
	}
	return f
}

func A2UIPreview(turnID, previewID, targetSurfaceID, state string, rev uint64, surface any) p.StreamFrame {
	var raw json.RawMessage
	if surface != nil {
		data, err := json.Marshal(surface)
		if err != nil {
			panic(err)
		}
		raw = data
	}
	f, err := p.NewActivityFrame(p.EventActivitySnapshot, "", turnID, "a2ui-preview-"+previewID, p.ActivityA2UIPreview, p.A2UIPreviewContent{
		PreviewID:       previewID,
		TargetSurfaceID: targetSurfaceID,
		State:           state,
		Revision:        rev,
		Surface:         raw,
	})
	if err != nil {
		panic(err)
	}
	return f
}

func Media(turnID string, value p.MediaEventValue) p.StreamFrame {
	f, err := p.NewCustomFrame("", turnID, p.CustomMedia, value)
	if err != nil {
		panic(err)
	}
	return f
}

func Failover(turnID string, value p.ModelFailoverEventValue) p.StreamFrame {
	f, err := p.NewCustomFrame("", turnID, p.CustomModelFailover, value)
	if err != nil {
		panic(err)
	}
	return f
}

func ContextUsage(usage p.ChatContextUsage) p.StreamFrame {
	f, err := p.NewCustomFrame("", "", p.CustomContextUsage, usage)
	if err != nil {
		panic(err)
	}
	return f
}

func Compaction(id, phase string) p.StreamFrame {
	f, err := p.NewCustomFrame("", "", p.CustomSessionCompaction, p.SessionCompactionEventValue{
		ID:    id,
		Phase: phase,
	})
	if err != nil {
		panic(err)
	}
	return f
}

func Retract(id string) p.StreamFrame {
	f, err := p.NewCustomFrame("", "", p.CustomMessageRetract, p.MessageRetractEventValue{
		MessageID: id,
	})
	if err != nil {
		panic(err)
	}
	return f
}
