package pico

import (
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/genui"
)

const (
	MessageKindGenUI          = genui.PresentationType
	MessageKindThought        = bus.KindThought
	MessageKindToolCalls      = bus.KindToolCalls
	MessageKindToolResult     = bus.KindToolResult
	MessageKindToolFeedback   = bus.KindToolFeedback
	MessageKindApproval       = bus.KindApproval
	MessageKindApprovalNotice = bus.KindApprovalNotice
	MessageKindModelFailover  = bus.KindModelFailover
)

func rejected(id, code, message string) protocol.StreamFrame {
	return protocol.MustStreamFrame(protocol.FrameInputRejected, "", "", protocol.InputRejectedPayload{
		RequestID: id,
		Code:      code,
		Message:   message,
		Retryable: code == "busy" || code == "delivery_failed",
	})
}

func custom(turn, name string, value any) protocol.StreamFrame {
	f, err := protocol.NewCustomFrame("", turn, name, value)
	if err != nil {
		panic(err)
	}
	return f
}

func contextUsage(u *bus.ContextUsage) *protocol.ChatContextUsage {
	if u == nil {
		return nil
	}
	return &protocol.ChatContextUsage{
		UsedTokens:        u.UsedTokens,
		TotalTokens:       u.TotalTokens,
		HistoryTokens:     u.HistoryTokens,
		CompressAtTokens:  u.CompressAtTokens,
		SummarizeAtTokens: u.SummarizeAtTokens,
		Percent:           u.UsedPercent,
	}
}

func tokenUsage(u *bus.TokenUsage) *protocol.UsageMeta {
	if u == nil {
		return nil
	}
	total := u.TotalTokens
	if total <= 0 {
		total = u.InputTokens + u.OutputTokens
	}
	if total <= 0 && u.CostUSD <= 0 {
		return nil
	}
	return &protocol.UsageMeta{UsageTotals: protocol.UsageTotals{
		TotalTokens:         total,
		InputTokens:         u.InputTokens,
		OutputTokens:        u.OutputTokens,
		CacheCreationTokens: u.CacheCreationTokens,
		CacheReadTokens:     u.CacheReadTokens,
		CostUSD:             u.CostUSD,
		Requests:            u.Requests,
	}, ContextTokens: u.ContextTokens, DurationMS: u.DurationMS, ElapsedMS: u.ElapsedMS, ToolDurationMS: u.ToolDurationMS, ToolCalls: u.ToolCalls, AverageTTFTMS: float64(u.AverageTTFTMS)}
}
