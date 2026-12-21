package channels

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// ProjectFrame filters or degrades a canonical AG-UI StreamFrame
// according to a target connection or channel's negotiated ClientCapabilities.
// Returning nil means the target does not support this event and must not
// receive it.
func ProjectFrame(frame protocol.StreamFrame, caps bus.ClientCapabilities) []protocol.StreamFrame {
	switch frame.Type {
	case protocol.EventTextMessageEnd:
		if !caps.SupportsEphemeral(bus.EphemeralContextUsage) {
			end, err := protocol.DecodePayload[protocol.TextMessageEndPayload](frame)
			if err != nil {
				return nil
			}
			if end.ContextUsage != nil {
				end.ContextUsage = nil
				frame.Payload, _ = json.Marshal(end)
			}
		}
		return []protocol.StreamFrame{frame}
	case protocol.EventReasoningStart,
		protocol.EventReasoningMessageStart,
		protocol.EventReasoningMessageContent,
		protocol.EventReasoningMessageEnd,
		protocol.EventReasoningEnd:
		if !caps.Reasoning {
			return nil
		}
		return []protocol.StreamFrame{frame}

	case protocol.EventStepStarted, protocol.EventStepFinished:
		// The text-only bridge needs step boundaries to distinguish a
		// progress message from the answer without seeing tool arguments.
		if !caps.Reasoning && !caps.ToolActivity.Calls && !caps.ToolActivity.Results {
			step, err := protocol.DecodePayload[protocol.StepPayload](frame)
			if err != nil {
				return nil
			}
			step.StepMetadata = protocol.StepMetadata{}
			frame.Payload, _ = json.Marshal(step)
		}
		return []protocol.StreamFrame{frame}

	case protocol.EventToolCallStart, protocol.EventToolCallArgs, protocol.EventToolCallEnd:
		if !caps.ToolActivity.Calls {
			return nil
		}
		return []protocol.StreamFrame{frame}

	case protocol.EventToolCallResult:
		if !caps.ToolActivity.Results {
			return nil
		}
		return []protocol.StreamFrame{frame}

	case protocol.EventActivitySnapshot, protocol.EventActivityDelta:
		return projectActivityFrame(frame, caps)

	case protocol.EventCustom:
		return projectCustomFrame(frame, caps)

	case protocol.FrameInteractionDone:
		if !caps.HasGenUI() {
			return nil
		}
		return []protocol.StreamFrame{frame}

	case protocol.FrameSessionActivity:
		if !caps.SupportsEphemeral(bus.EphemeralSessionActivity) {
			return nil
		}
		return []protocol.StreamFrame{frame}

	default:
		return []protocol.StreamFrame{frame}
	}
}

func projectActivityFrame(frame protocol.StreamFrame, caps bus.ClientCapabilities) []protocol.StreamFrame {
	p, err := protocol.ActivityUpdate(frame)
	if err != nil {
		return nil
	}
	activityType, messageID, rawContent := p.ActivityType, p.MessageID, p.Content

	switch activityType {
	case protocol.ActivityToolOutput:
		if !caps.ToolActivity.LiveOutput {
			return nil
		}
		return []protocol.StreamFrame{frame}

	case protocol.ActivityToolFeedback:
		if !caps.ToolActivity.Feedback {
			return nil
		}
		return []protocol.StreamFrame{frame}

	case protocol.ActivityApproval:
		switch caps.Approvals {
		case bus.ApprovalInteractive:
			return []protocol.StreamFrame{frame}
		case bus.ApprovalText:
			var content protocol.ApprovalActivityContent
			if err := json.Unmarshal(rawContent, &content); err != nil {
				return nil
			}
			text := strings.TrimSpace(content.Text)
			if text == "" {
				text = strings.TrimSpace(content.Notice)
			}
			if text == "" && content.Status != "" && content.Status != "pending" {
				text = "Approval " + content.Status
			}
			if text == "" && content.Command != "" {
				text = fmt.Sprintf("Approval required (%s): %s", content.Status, content.Command)
			}
			if text == "" {
				return nil
			}
			if frame.Type == protocol.EventActivityDelta {
				messageID += ":resolution"
			}
			return TextFallbackFrames(frame, messageID, text, protocol.ActivityApproval)
		default:
			return nil
		}

	case protocol.ActivityGenUIPreview:
		if caps.A2UIOnly() {
			return nil
		}
		var preview protocol.GenUIPreviewContent
		if !caps.HasGenUI() || json.Unmarshal(rawContent, &preview) != nil || !caps.SupportsGenUI(preview.Kind, preview.CanvasKind) {
			return nil
		}
		return []protocol.StreamFrame{frame}

	case protocol.ActivityGenUISnapshot, protocol.ActivityGenUIDelta:
		if caps.HasGenUI() {
			return []protocol.StreamFrame{frame}
		}
		if activityType != protocol.ActivityGenUIDelta {
			return nil
		}
		var delta protocol.GenUIDeltaContent
		if err := json.Unmarshal(rawContent, &delta); err != nil || strings.TrimSpace(delta.Fallback) == "" {
			return nil
		}
		return TextFallbackFrames(frame, messageID, delta.Fallback, protocol.ActivityGenUIDelta)

	default:
		return []protocol.StreamFrame{frame}
	}
}

func projectCustomFrame(frame protocol.StreamFrame, caps bus.ClientCapabilities) []protocol.StreamFrame {
	custom, err := protocol.DecodePayload[protocol.CustomEventPayload](frame)
	if err != nil {
		return nil
	}
	switch custom.Name {
	case protocol.CustomMessageReplace:
		var edit protocol.MessageReplaceEventValue
		if json.Unmarshal(custom.Value, &edit) != nil || edit.Role == "reasoning" && !caps.Reasoning {
			return nil
		}
		return []protocol.StreamFrame{frame}
	case protocol.CustomContextUsage:
		if !caps.SupportsEphemeral(bus.EphemeralContextUsage) {
			return nil
		}
		return []protocol.StreamFrame{frame}

	case protocol.CustomSessionCompaction:
		if !caps.SupportsEphemeral(bus.EphemeralCompaction) {
			return nil
		}
		return []protocol.StreamFrame{frame}

	case protocol.CustomModelFailover:
		if !caps.SupportsEphemeral(bus.EphemeralModelFailover) {
			return nil
		}
		return []protocol.StreamFrame{frame}

	case protocol.CustomSteeringInjected:
		if !caps.Steering {
			return nil
		}
		return []protocol.StreamFrame{frame}

	case protocol.CustomMCPRPC:
		if caps.GenUI == nil || !caps.GenUI.MCPApps {
			return nil
		}
		return []protocol.StreamFrame{frame}

	case protocol.CustomMedia:
		var media protocol.MediaEventValue
		if err := json.Unmarshal(custom.Value, &media); err != nil {
			return nil
		}
		var native, fallback []protocol.Attachment
		for _, att := range media.Attachments {
			if caps.SupportsMultimodal(att.Type) {
				native = append(native, att)
			} else {
				fallback = append(fallback, att)
			}
		}
		var out []protocol.StreamFrame
		if len(native) > 0 {
			if len(native) == len(media.Attachments) {
				out = append(out, frame)
			} else {
				copyMedia := media
				copyMedia.Attachments = native
				if f, err := protocol.NewCustomFrame(frame.SessionID, frame.TurnID, protocol.CustomMedia, copyMedia); err == nil {
					f.Timestamp = frame.Timestamp
					out = append(out, f)
				}
			}
		}
		if len(fallback) > 0 {
			var lines []string
			if strings.TrimSpace(media.Content) != "" && len(native) == 0 {
				lines = append(lines, strings.TrimSpace(media.Content))
			}
			for _, att := range fallback {
				label := att.Filename
				if label == "" {
					label = att.Type
				}
				lines = append(lines, fmt.Sprintf("[%s] %s", label, att.URL))
			}
			id := media.MessageID
			if len(native) > 0 {
				id += ":links"
			}
			out = append(out, TextFallbackFrames(frame, id, strings.Join(lines, "\n"), protocol.CustomMedia)...)
		}
		return out

	default:
		return []protocol.StreamFrame{frame}
	}
}

// TextFallbackFrames preserves the source of a plain-text projection so
// bridges can route approvals immediately and retain independent deliveries.
func TextFallbackFrames(origin protocol.StreamFrame, messageID, text, source string) []protocol.StreamFrame {
	if messageID == "" {
		messageID = origin.ID
	}
	start := protocol.MustStreamFrame(
		protocol.EventTextMessageStart,
		origin.SessionID,
		origin.TurnID,
		protocol.TextMessageStartPayload{
			MessageID:         messageID,
			Role:              "assistant",
			TextStartMetadata: protocol.TextStartMetadata{Tag: source},
		},
	)
	content := protocol.MustStreamFrame(
		protocol.EventTextMessageContent,
		origin.SessionID,
		origin.TurnID,
		protocol.TextMessageContentPayload{
			MessageID: messageID,
			Delta:     text,
		},
	)
	end := protocol.MustStreamFrame(
		protocol.EventTextMessageEnd,
		origin.SessionID,
		origin.TurnID,
		protocol.TextMessageEndPayload{
			MessageID: messageID,
		},
	)
	start.Timestamp, content.Timestamp, end.Timestamp = origin.Timestamp, origin.Timestamp, origin.Timestamp
	return []protocol.StreamFrame{start, content, end}
}
