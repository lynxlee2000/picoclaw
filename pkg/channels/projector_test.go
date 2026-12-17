package channels

import (
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestProjectFrame_ReasoningAndToolsFiltered(t *testing.T) {
	plain := bus.TextOnlyCapabilities()
	native := protocol.NativeClientCapabilities()

	reasoning := protocol.MustStreamFrame(protocol.EventReasoningMessageContent, "s1", "t1", protocol.ReasoningMessageContentPayload{
		MessageID: "r1",
		Delta:     "thinking",
	})
	if got := ProjectFrame(reasoning, plain); len(got) != 0 {
		t.Fatalf("plain client should not receive reasoning, got %d frames", len(got))
	}
	if got := ProjectFrame(reasoning, native); len(got) != 1 {
		t.Fatalf("native client should receive reasoning, got %d frames", len(got))
	}

	toolStart := protocol.MustStreamFrame(protocol.EventToolCallStart, "s1", "t1", protocol.ToolCallStartPayload{
		ToolCallID:   "call-1",
		ToolCallName: "exec",
		BatchID:      "b1",
	})
	if got := ProjectFrame(toolStart, plain); len(got) != 0 {
		t.Fatalf("plain client should not receive tool calls, got %d", len(got))
	}
	if got := ProjectFrame(toolStart, native); len(got) != 1 {
		t.Fatalf("native client should receive tool calls, got %d", len(got))
	}
}

func TestProjectFrame_GenUIDegradesToTextForNonGenUIClients(t *testing.T) {
	deltaFrame, err := protocol.NewActivityFrame(
		protocol.EventActivityDelta,
		"s1",
		"t1",
		"card-1",
		protocol.ActivityGenUIDelta,
		protocol.GenUIDeltaContent{
			Epoch:      "e1",
			Sequence:   1,
			Operations: []byte(`[]`),
			Fallback:   "Order confirmed: #42",
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if got := ProjectFrame(deltaFrame, protocol.NativeClientCapabilities()); len(got) != 1 || got[0].Type != protocol.EventActivityDelta {
		t.Fatalf("native client expected ACTIVITY_DELTA, got %+v", got)
	}

	webGot := ProjectFrame(deltaFrame, protocol.WebClientCapabilities().WithoutGenUI())
	if len(webGot) != 3 ||
		webGot[0].Type != protocol.EventTextMessageStart ||
		webGot[1].Type != protocol.EventTextMessageContent ||
		webGot[2].Type != protocol.EventTextMessageEnd {
		t.Fatalf("web client without GenUI expected 3 text fallback frames, got %+v", webGot)
	}
	content, err := protocol.DecodePayload[protocol.TextMessageContentPayload](webGot[1])
	if err != nil || content.Delta != "Order confirmed: #42" || !content.Snapshot {
		t.Fatalf("unexpected fallback content: %+v, err=%v", content, err)
	}
}

func TestProjectFrame_ApprovalDegradesByMode(t *testing.T) {
	approvalFrame, err := protocol.NewActivityFrame(
		protocol.EventActivitySnapshot,
		"s1",
		"t1",
		"ap-1",
		protocol.ActivityApproval,
		protocol.ApprovalActivityContent{
			Token:   "tok-1",
			Command: "rm -rf /tmp/demo",
			Status:  "pending",
			Text:    "Approve rm -rf /tmp/demo?",
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if got := ProjectFrame(approvalFrame, bus.ClientCapabilities{Approvals: bus.ApprovalNone}); len(got) != 0 {
		t.Fatalf("ApprovalNone expected 0 frames, got %d", len(got))
	}
	if got := ProjectFrame(approvalFrame, bus.ClientCapabilities{Approvals: bus.ApprovalInteractive}); len(got) != 1 || got[0].Type != protocol.EventActivitySnapshot {
		t.Fatalf("ApprovalInteractive expected snapshot, got %+v", got)
	}
	textGot := ProjectFrame(approvalFrame, bus.ClientCapabilities{Approvals: bus.ApprovalText})
	if len(textGot) != 3 || textGot[1].Type != protocol.EventTextMessageContent {
		t.Fatalf("ApprovalText expected text fallback frames, got %+v", textGot)
	}
}

func TestProjectFrame_EphemeralAndMultimodalFiltering(t *testing.T) {
	ctxFrame, err := protocol.NewCustomFrame("s1", "t1", protocol.CustomContextUsage, protocol.ChatContextUsage{
		UsedTokens: 100, TotalTokens: 1000, Percent: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := ProjectFrame(ctxFrame, bus.TextOnlyCapabilities()); len(got) != 0 {
		t.Fatalf("text-only client should not receive context usage")
	}
	if got := ProjectFrame(ctxFrame, protocol.WebClientCapabilities().WithoutGenUI()); len(got) != 1 {
		t.Fatalf("web client should receive context usage")
	}

	mediaFrame, err := protocol.NewCustomFrame("s1", "t1", protocol.CustomMedia, protocol.MediaEventValue{
		MessageID: "m-media",
		Attachments: []protocol.Attachment{
			{Type: "image", Filename: "chart.png", URL: "/pico/media/1"},
			{Type: "audio", Filename: "note.wav", URL: "/pico/media/2"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Image-only client gets native image media + text fallback for audio.
	imgOnly := bus.ClientCapabilities{Multimodal: bus.MultimodalClientCap{Image: true}}
	got := ProjectFrame(mediaFrame, imgOnly)
	if len(got) != 4 || got[0].Type != protocol.EventCustom || got[2].Type != protocol.EventTextMessageContent {
		t.Fatalf("expected 1 media frame + 3 text fallback frames, got %d: %+v", len(got), got)
	}
}

func TestProjectFrame_GenUIPreviewRequiresGenUICapability(t *testing.T) {
	previewFrame, err := protocol.NewActivityFrame(
		protocol.EventActivityDelta,
		"s1",
		"t1",
		"genui-preview-p1",
		protocol.ActivityGenUIPreview,
		protocol.GenUIPreviewContent{
			PreviewID: "p1", Kind: "card",
			State:    "streaming",
			Revision: 1,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := ProjectFrame(previewFrame, bus.TextOnlyCapabilities()); len(got) != 0 {
		t.Fatalf("text-only client should not receive genui-preview, got %d frames", len(got))
	}
	genuiCaps := bus.ClientCapabilities{GenUI: &bus.GenUIClientCap{Card: true}}
	if got := ProjectFrame(previewFrame, genuiCaps); len(got) != 1 || got[0].Type != protocol.EventActivityDelta {
		t.Fatalf("GenUI client expected 1 preview frame, got %+v", got)
	}
}
