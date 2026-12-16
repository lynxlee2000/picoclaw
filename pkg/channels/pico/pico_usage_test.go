package pico

import (
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
)

func TestSetTokenUsagePayloadTurnCounters(t *testing.T) {
	t.Run("populates turn usage block when counts present", func(t *testing.T) {
		payload := map[string]any{PayloadKeyContent: "hi"}
		setTokenUsagePayload(payload, &bus.TokenUsage{
			InputTokens:    1234,
			OutputTokens:   567,
			TotalTokens:    1801,
			Requests:       4,
			ContextTokens:  320,
			DurationMS:     4200,
			ElapsedMS:      8500,
			ToolDurationMS: 3600,
			ToolCalls:      7,
			AverageTTFTMS:  700,
		})

		raw, ok := payload[PayloadKeyUsage]
		if !ok {
			t.Fatalf("expected %q key in payload", PayloadKeyUsage)
		}
		usage, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("usage block is not a map: %T", raw)
		}
		if usage["input_tokens"] != 1234 {
			t.Errorf("input_tokens = %v, want 1234", usage["input_tokens"])
		}
		if usage["output_tokens"] != 567 {
			t.Errorf("output_tokens = %v, want 567", usage["output_tokens"])
		}
		if usage["total_tokens"] != 1801 {
			t.Errorf("total_tokens = %v, want 1801", usage["total_tokens"])
		}
		if usage["requests"] != 4 {
			t.Errorf("requests = %v, want 4", usage["requests"])
		}
		if usage["context_tokens"] != 320 {
			t.Errorf("context_tokens = %v, want 320", usage["context_tokens"])
		}
		if usage["duration_ms"] != int64(4200) {
			t.Errorf("duration_ms = %v, want 4200", usage["duration_ms"])
		}
		if usage["elapsed_ms"] != int64(8500) {
			t.Errorf("elapsed_ms = %v, want 8500", usage["elapsed_ms"])
		}
		if usage["tool_duration_ms"] != int64(3600) {
			t.Errorf("tool_duration_ms = %v, want 3600", usage["tool_duration_ms"])
		}
		if usage["tool_calls"] != 7 {
			t.Errorf("tool_calls = %v, want 7", usage["tool_calls"])
		}
		if usage["average_ttft_ms"] != int64(700) {
			t.Errorf("average_ttft_ms = %v, want 700", usage["average_ttft_ms"])
		}
	})

	t.Run("omits usage block when both counts zero", func(t *testing.T) {
		payload := map[string]any{PayloadKeyContent: "hi"}
		setTokenUsagePayload(payload, &bus.TokenUsage{})
		if _, ok := payload[PayloadKeyUsage]; ok {
			t.Errorf("expected no %q key when counts are zero", PayloadKeyUsage)
		}
	})
}

func TestSetTokenUsagePayload(t *testing.T) {
	t.Run("includes cache counters", func(t *testing.T) {
		payload := map[string]any{PayloadKeyContent: "hi"}
		setTokenUsagePayload(payload, &bus.TokenUsage{
			InputTokens:         100,
			OutputTokens:        50,
			TotalTokens:         150,
			CacheReadTokens:     40,
			CacheCreationTokens: 10,
			CostUSD:             0.0123,
		})

		raw, ok := payload[PayloadKeyUsage].(map[string]any)
		if !ok {
			t.Fatalf("usage block is not a map: %T", payload[PayloadKeyUsage])
		}
		if raw["cache_read_tokens"] != 40 {
			t.Errorf("cache_read_tokens = %v, want 40", raw["cache_read_tokens"])
		}
		if raw["cache_creation_tokens"] != 10 {
			t.Errorf("cache_creation_tokens = %v, want 10", raw["cache_creation_tokens"])
		}
		if raw["cost_usd"] != 0.0123 {
			t.Errorf("cost_usd = %v, want 0.0123", raw["cost_usd"])
		}
	})

	t.Run("omits nil usage", func(t *testing.T) {
		payload := map[string]any{PayloadKeyContent: "hi"}
		setTokenUsagePayload(payload, nil)
		if _, ok := payload[PayloadKeyUsage]; ok {
			t.Errorf("expected no %q key for nil usage", PayloadKeyUsage)
		}
	})
}

func captureStreamer(sent *[]PicoMessage) *picoStreamer {
	ch := &PicoChannel{broadcastFn: func(_ string, msg PicoMessage) error {
		*sent = append(*sent, msg)
		return nil
	}}
	return &picoStreamer{channel: ch, chatID: "c1", recordID: "reply", turn: &typingTurn{id: "request"}}
}

func TestStreamerEmitsUsageOnFinalize(t *testing.T) {
	for _, streamed := range []bool{false, true} {
		var sent []PicoMessage
		s := captureStreamer(&sent)
		want := TypeMessageCreate
		if streamed {
			if err := s.Update(t.Context(), "answer"); err != nil {
				t.Fatal(err)
			}
			want = TypeMessageUpdate
		}
		s.SetTurnUsage(bus.TokenUsage{InputTokens: 100, OutputTokens: 40, TotalTokens: 140, Requests: 2, ContextTokens: 60})
		sent = nil
		if err := s.Finalize(t.Context(), "answer"); err != nil {
			t.Fatal(err)
		}
		if len(sent) != 1 || sent[0].Type != want || sent[0].Payload[PayloadKeyFinal] != true {
			t.Fatalf("expected one final %s: %+v", want, sent)
		}
		usage, ok := sent[0].Payload[PayloadKeyUsage].(map[string]any)
		if !ok || usage["requests"] != 2 || usage["context_tokens"] != 60 {
			t.Fatalf("incorrect usage: %+v", sent[0].Payload)
		}
	}
}

func TestInterleavedStreamKeepsReasoningSeparate(t *testing.T) {
	var sent []PicoMessage
	s := captureStreamer(&sent)
	s.minGrowth = 10
	ctx := t.Context()
	if err := s.UpdateReasoning(ctx, "检查"); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, "答"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateReasoning(ctx, "检查中"); err != nil {
		t.Fatal(err)
	}
	s.SetTurnUsage(bus.TokenUsage{InputTokens: 5})
	if err := s.FinalizeReasoning(ctx, "检查完成"); err != nil {
		t.Fatal(err)
	}
	if err := s.Finalize(ctx, "答复"); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 4 {
		t.Fatalf("unexpected throttling: %+v", sent)
	}
	for i, msg := range sent {
		p := msg.Payload
		if p["turn_id"] != "request" || (msg.Type == TypeMessageCreate) != (i < 2) {
			t.Fatalf("frame %d lost identity: %+v", i, msg)
		}
		if i%2 == 0 {
			if p["message_id"] != "reply:thought" || p[PayloadKeyKind] != MessageKindThought ||
				p["thought"] != nil || p[PayloadKeyFinal] != nil || p[PayloadKeyUsage] != nil {
				t.Fatalf("unexpected thought payload: %+v", p)
			}
		} else if p["message_id"] != "reply" || p[PayloadKeyKind] != nil {
			t.Fatalf("unexpected answer payload: %+v", p)
		}
	}
	if sent[2].Payload[PayloadKeyContent] != "检查完成" || sent[3].Payload[PayloadKeyFinal] != true || sent[3].Payload[PayloadKeyUsage] == nil {
		t.Fatalf("lost final state: %+v", sent)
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
