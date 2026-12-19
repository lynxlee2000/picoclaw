package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/genui/audit"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/redact"
	integrationtools "github.com/sipeed/picoclaw/pkg/tools/integration"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
)

type appReplyKey struct{}
type appReply struct{ result any }

func isAppCall(msg bus.InboundMessage) bool {
	ev := msg.Context.Interaction
	return ev != nil && ev.MCPServer != ""
}

func (al *AgentLoop) replyApp(msg bus.InboundMessage, result any) {
	reply, ok := al.interactionHandler(msg).(interface{ ReplyApp(bus.InboundMessage, any) })
	if !ok {
		logger.WarnCF("agent", "Missing MCP App reply handler", map[string]any{"channel": msg.Channel})
		return
	}
	if result == nil {
		logger.DebugCF("agent", "MCP App request rejected", map[string]any{"tool": msg.Context.Interaction.MCPTool})
	}
	reply.ReplyApp(msg, result)
}

// App calls are exact requests, never prompts asking a model to pick a tool.
func (al *AgentLoop) handleAppCall(ctx context.Context, agent *AgentInstance, msg bus.InboundMessage, opts processOptions) {
	ev := *msg.Context.Interaction
	handler := al.interactionHandler(msg)
	if _, ok := handler.(interface{ ReplyApp(bus.InboundMessage, any) }); !ok {
		logger.WarnCF("agent", "Missing MCP App reply handler", map[string]any{"channel": msg.Channel})
		return
	}
	response, _ := ctx.Value(appReplyKey{}).(*appReply)
	if response == nil {
		response = &appReply{}
		defer func() { al.replyApp(msg, response.result) }()
	}
	name := integrationtools.MCPToolName(ev.MCPServer, ev.MCPTool)
	access := toolsForRequest(agent, opts.TurnProfile, &msg.Context, opts.NoHistory)
	if access.capabilities.GenUI == nil || !access.capabilities.GenUI.MCPApps || access.denial(name) != "" {
		return
	}
	registered, _ := agent.Tools.AppTool(name)
	tool, ok := registered.(*integrationtools.MCPTool)
	if !ok || !tool.AppTarget(ev.MCPServer, ev.MCPTool) {
		return
	}
	var args map[string]any
	if json.Unmarshal([]byte(ev.MCPArguments), &args) != nil {
		return
	}
	turn := newTurnContext(&msg.Context, opts.Dispatch.RouteResult, opts.Dispatch.SessionScope)
	meta := HookMeta{AgentID: agent.ID, SessionKey: opts.Dispatch.SessionKey, Source: "mcp_app"}
	call, decision := al.hooks.BeforeTool(ctx, &ToolCallHookRequest{Context: turn, Meta: meta, Tool: name, Arguments: args, Channel: msg.Channel, ChatID: msg.ChatID})
	if decision.Action != HookActionContinue || call == nil || call.Tool != name {
		return
	}
	if err := agent.Tools.ValidateArgs(tool, call.Arguments); err != nil {
		logger.WarnCF("agent", "MCP App argument validation failed", map[string]any{"tool": name, "error": err.Error()})
		response.result = bus.AppRPCError("Invalid tool arguments")
		return
	}
	req := &ToolApprovalRequest{ToolCallID: msg.MessageID, Context: turn, Meta: meta, Tool: name, Arguments: call.Arguments}
	if !al.hooks.ApproveTool(ctx, req).Approved {
		return
	}
	if !tool.AppAutoApproved() {
		raw, e := json.Marshal(call.Arguments)
		if e != nil {
			return
		}
		h := execUnknownCommandApprovalHook{agent: al}
		approvalCtx, cancel := context.WithTimeout(ctx, h.ApprovalTimeout())
		defer cancel()
		approval, e := h.requestUserApproval(approvalCtx, req, approvalSpec{
			prompt: "an MCP App tool call", subject: "MCP App tool call", label: "Tool call",
			value: fmt.Sprintf("MCP %q / %q %s", ev.MCPServer, ev.MCPTool, raw), reason: "MCP App tool call requires host approval",
		})
		if e != nil || !approval.Approved {
			return
		}
	}
	current, e := handler.InteractionCurrent(ctx, msg.ChatID, ev)
	if e != nil || !current {
		return
	}
	if latest, _ := agent.Tools.AppTool(name); latest != tool || ctx.Err() != nil {
		return
	}
	ctx = toolshared.WithToolInboundContext(ctx, msg.Channel, msg.ChatID, msg.MessageID, "")
	ctx = toolshared.WithToolSessionContext(ctx, agent.ID, meta.SessionKey, (*bus.OutboundScope)(opts.Dispatch.SessionScope))
	start := time.Now()
	r, e := tool.CallFromApp(ctx, call.Arguments)
	raw, marshalErr := json.Marshal(r)
	result := toolshared.ErrorResult("Tool execution failed")
	if e == nil && r != nil && marshalErr == nil {
		result = toolshared.NewToolResult(redact.Content(al.GetConfig().FilterSensitiveData(string(raw))))
		result.IsError = r.IsError
	}
	after, decision := al.hooks.AfterTool(ctx, &ToolResultHookResponse{Context: turn, Meta: meta, Tool: name, Arguments: call.Arguments, Result: result, Duration: time.Since(start)})
	if e != nil || r == nil || marshalErr != nil {
		logger.WarnCF("agent", "MCP App call failed", map[string]any{"tool": name})
		response.result = bus.AppRPCError("Tool execution failed or result unavailable")
		return
	}
	if (decision.Action != HookActionContinue && decision.Action != HookActionModify) || after == nil || after.Result == nil {
		response.result = bus.AppRPCError("Tool result withheld")
		return
	}
	raw = []byte(redact.Content(al.GetConfig().FilterSensitiveData(after.Result.ForLLM)))
	if len(raw) > genui.MaxCardDataBytes {
		response.result = bus.AppRPCError("Tool result exceeds size limit")
		logger.WarnCF("agent", "MCP App result exceeds size limit", map[string]any{"tool": name, "bytes": len(raw)})
		return
	}
	if !json.Valid(raw) || len(raw) == 0 || raw[0] != '{' {
		response.result = bus.AppRPCError("Tool result unavailable")
		return
	}
	response.result = json.RawMessage(raw)
}

func (al *AgentLoop) sanitizeString(s string) string {
	return redact.Content(al.GetConfig().FilterSensitiveData(s))
}

func sanitizeJSONValue(v any, clean func(string) string) any {
	switch x := v.(type) {
	case string:
		return clean(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = sanitizeJSONValue(item, clean)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = sanitizeJSONValue(val, clean)
		}
		return out
	default:
		return v
	}
}

func sanitizeJSONMap(m map[string]any, clean func(string) string) (map[string]any, error) {
	if m == nil {
		return nil, nil
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	var decoded map[string]any
	if err = json.Unmarshal(raw, &decoded); err != nil {
		return nil, err
	}
	res, _ := sanitizeJSONValue(decoded, clean).(map[string]any)
	return res, nil
}

// sendExternalPresentation sanitizes a detached copy of an external tool's
// presentation (MCP App or A2A) and audits card ops before journaling or delivery.
func (al *AgentLoop) sendExternalPresentation(ctx context.Context, p bus.Presentation, text string) error {
	batch, ok := p.(*genui.Batch)
	if !ok || batch == nil {
		return nil
	}
	cleanStr := al.sanitizeString
	cloned := &genui.Batch{
		CheckUpdate:   batch.CheckUpdate,
		SkipUnchanged: batch.SkipUnchanged,
		PreviewID:     batch.PreviewID,
		Operations:    make([]genui.Op, 0, len(batch.Operations)),
	}
	for _, op := range batch.Operations {
		opCopy := op
		opCopy.Title = cleanStr(opCopy.Title)
		if op.Card != nil {
			cardCopy := *op.Card
			if cardCopy.Data != nil {
				cleanedData, err := sanitizeJSONMap(cardCopy.Data, cleanStr)
				if err != nil {
					return err
				}
				cardCopy.Data = cleanedData
			}
			var cardErr error
			for _, f := range audit.AuditCard(&cardCopy) {
				if f.Severity == audit.SeverityError {
					cardErr = f
					break
				}
			}
			if cardErr != nil {
				logger.WarnCF("agent", "External card presentation rejected by audit", map[string]any{"id": opCopy.ID, "error": cardErr.Error()})
				continue
			}
			opCopy.Card = &cardCopy
		}
		if op.Canvas != nil {
			canvasCopy := *op.Canvas
			canvasCopy.Source = cleanStr(canvasCopy.Source)
			canvasCopy.Summary = cleanStr(canvasCopy.Summary)
			if op.Canvas.MCPApp != nil {
				metaCopy := *op.Canvas.MCPApp
				var err error
				if metaCopy.ToolInput, err = sanitizeJSONMap(metaCopy.ToolInput, cleanStr); err != nil {
					return err
				}
				if metaCopy.ToolResult, err = sanitizeJSONMap(metaCopy.ToolResult, cleanStr); err != nil {
					return err
				}
				canvasCopy.MCPApp = &metaCopy
			}
			opCopy.Canvas = &canvasCopy
		}
		cloned.Operations = append(cloned.Operations, opCopy)
	}
	if len(cloned.Operations) == 0 {
		return nil
	}
	return al.sendPresentation(ctx, cloned, cleanStr(text))
}

func (al *AgentLoop) sendAppPresentation(ctx context.Context, batch *genui.Batch, text string) error {
	return al.sendExternalPresentation(ctx, batch, text)
}
