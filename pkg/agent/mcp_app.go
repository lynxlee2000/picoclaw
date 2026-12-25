package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"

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
	if !ev.MCPDeadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, ev.MCPDeadline)
		defer cancel()
		if ctx.Err() != nil {
			return
		}
	}
	name := integrationtools.MCPToolName(ev.MCPServer, ev.MCPTool)
	access := toolsForRequest(al.GetConfig(), agent, opts.TurnProfile, &msg.Context, opts.NoHistory)
	if !access.capabilities.SupportsCatalog(a2ui.MCPCatalog) || access.denial(name) != "" {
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
	toolUseID := strings.TrimSpace(msg.MessageID)
	if toolUseID == "" {
		toolUseID = rand.Text()
	}
	portableAllowed, portableDenied, denyReason := al.runPortablePreToolUseForAgent(
		ctx, agent, agent.ID, meta.SessionKey, toolUseID, name, tool, call.Arguments,
	)
	if portableDenied {
		logger.InfoCF("agent", "MCP App call denied by plugin hook", map[string]any{"tool": name, "reason": denyReason})
		return
	}
	req := &ToolApprovalRequest{
		ToolCallID:          toolUseID,
		Context:             turn,
		Meta:                meta,
		Tool:                name,
		Arguments:           call.Arguments,
		PortableHookAllowed: portableAllowed,
	}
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
		result.PortableMeta = &toolshared.PortableResultMeta{MCPCallResult: r}
	}
	after, decision := al.hooks.AfterTool(ctx, &ToolResultHookResponse{Context: turn, Meta: meta, Tool: name, Arguments: call.Arguments, Result: result, Duration: time.Since(start)})
	allowedAfter := decision.Action == HookActionContinue || decision.Action == HookActionModify
	if allowedAfter {
		postResult := result
		if after != nil && after.Result != nil {
			postResult = after.Result
		}
		_ = al.runPortablePostToolUseForAgent(ctx, agent, agent.ID, meta.SessionKey, toolUseID, name, tool, call.Arguments, postResult)
	}
	if e != nil || r == nil || marshalErr != nil {
		logger.WarnCF("agent", "MCP App call failed", map[string]any{"tool": name})
		response.result = bus.AppRPCError("Tool execution failed or result unavailable")
		return
	}
	if !allowedAfter || after == nil || after.Result == nil {
		response.result = bus.AppRPCError("Tool result withheld")
		return
	}
	raw = []byte(redact.Content(al.GetConfig().FilterSensitiveData(after.Result.ForLLM)))
	if len(raw) > a2ui.MaxMessageBytes {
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

// Never mutate an MCP response or A2A artifact shared with another consumer.
func (al *AgentLoop) sendExternalPresentation(ctx context.Context, p bus.Presentation, text string) error {
	d, ok := p.(*a2ui.Delivery)
	if !ok || d == nil {
		return fmt.Errorf("invalid external surface")
	}
	clean := al.sanitizeString
	out := &a2ui.Delivery{MCP: d.MCP}
	for _, msg := range d.Messages {
		var obj map[string]any
		if err := json.Unmarshal(msg, &obj); err != nil {
			return err
		}
		raw, err := json.Marshal(sanitizeJSONValue(obj, clean))
		if err != nil {
			return err
		}
		out.Messages = append(out.Messages, raw)
	}
	if err := a2ui.Validate(out.Messages); err != nil {
		return err
	}
	return al.sendPresentation(ctx, out, clean(text))
}
