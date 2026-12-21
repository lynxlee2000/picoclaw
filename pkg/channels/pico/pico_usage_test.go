package pico

import (
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestStreamerFinalUsage(t *testing.T) {
	var sent []protocol.StreamFrame
	ch := newTestPicoChannel(t)
	ch.broadcastFn = func(_ string, f protocol.StreamFrame) error { sent = append(sent, f); return nil }
	s := picoStreamer{channel: ch, recordID: "m"}
	s.SetTurnUsage(bus.TokenUsage{InputTokens: 100, OutputTokens: 50, CacheReadTokens: 40, CacheCreationTokens: 10, CostUSD: 0.0123, Requests: 4, ContextTokens: 320, DurationMS: 4200, ElapsedMS: 8500, ToolDurationMS: 3600, ToolCalls: 7, AverageTTFTMS: 700})
	if err := s.FinalizeWithContext(t.Context(), "answer", &bus.ContextUsage{UsedTokens: 93}); err != nil {
		t.Fatal(err)
	}
	end := decode[protocol.TextMessageEndPayload](t, sent[len(sent)-1])
	u := end.Usage
	if end.MessageID != "m" || end.ContextUsage.UsedTokens != 93 || u.TotalTokens != 150 || u.InputTokens != 100 ||
		u.OutputTokens != 50 ||
		u.CacheReadTokens != 40 ||
		u.CacheCreationTokens != 10 ||
		u.CostUSD != 0.0123 ||
		u.Requests != 4 ||
		u.ContextTokens != 320 ||
		u.DurationMS != 4200 ||
		u.ElapsedMS != 8500 ||
		u.ToolDurationMS != 3600 ||
		u.ToolCalls != 7 ||
		u.AverageTTFTMS != 700 {
		t.Fatal(end, u)
	}
	if protocol.NewUsageMeta(nil) != nil || protocol.NewUsageMeta(&bus.TokenUsage{}) != nil {
		t.Fatal("empty usage")
	}
}

func TestPicoAllowsInlineDisplayRejectsHTMLDisguisedAsImage(t *testing.T) {
	if picoAllowsInlineDisplay("evil.png", "text/html") {
		t.Fatal("text/html with .png extension must not be displayed inline")
	}
	if picoAllowsInlineDisplay("evil.png", "text/html; charset=utf-8") {
		t.Fatal("text/html with charset and .png extension must not be displayed inline")
	}
	if picoAllowsInlineDisplay("vector.svg", "image/svg+xml") {
		t.Fatal("SVG must not be displayed inline")
	}
	if !picoAllowsInlineDisplay("photo.png", "image/png") {
		t.Fatal("image/png should be allowed inline")
	}
}
