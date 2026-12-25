package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/constants"
	"github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/tools"
)

const (
	approvalCanceled = "cancelled" //nolint:misspell // Existing approval.resolved wire value.
	// execApprovalTokenBytes is the entropy of an approval token. The hex form
	// is twice as long and is what the user replies with.
	execApprovalTokenBytes = 16
	// maxExecApprovalCommandRunes bounds the command shown in a prompt. A
	// longer unknown command cannot be reviewed safely in chat, so it is
	// denied instead of showing a truncated view the user might approve.
	maxExecApprovalCommandRunes = 12000
)

// execUnknownCommandApprovalHook asks the originating user to approve a
// command the AST risk classifier cannot resolve. It is mounted by every
// AgentLoop and reads the current config on each call, so a hot reload applies
// without remounting the hook.
type execUnknownCommandApprovalHook struct {
	agent *AgentLoop
}

type pendingExecApproval struct {
	origin   bus.InboundContext
	decision chan bool
	expires  time.Time
	ctx      context.Context
	item     ExecApproval
}

type ExecApproval struct {
	ToolCallID string    `json:"tool_call_id,omitempty"`
	Token      string    `json:"token"`
	Command    string    `json:"command"`
	Reason     string    `json:"reason,omitempty"`
	SessionKey string    `json:"session_key,omitempty"`
	ExpiresAt  time.Time `json:"expires_at"`
}

func (al *AgentLoop) ListPendingApprovals() []ExecApproval {
	items := make([]ExecApproval, 0)
	al.pendingExecApprovals.Range(func(_, value any) bool {
		p, ok := value.(*pendingExecApproval)
		if ok && time.Now().Before(p.expires) && (p.ctx == nil || p.ctx.Err() == nil) {
			items = append(items, p.item)
		}
		return true
	})
	return items
}

func (al *AgentLoop) ResolveExecApproval(token string, approve bool, principal string) bool {
	if principal != "owner" {
		return false
	}
	value, ok := al.pendingExecApprovals.Load(token)
	if !ok {
		return false
	}
	p, ok := value.(*pendingExecApproval)
	return ok && al.answerExecApproval(token, p, approve)
}

func (al *AgentLoop) answerExecApproval(token string, p *pendingExecApproval, approve bool) bool {
	if !time.Now().Before(p.expires) || (p.ctx != nil && p.ctx.Err() != nil) {
		return false
	}
	status := "denied"
	if approve {
		status = "approved"
	}
	return al.finishExecApproval(token, p, status)
}

func (al *AgentLoop) finishExecApproval(token string, p *pendingExecApproval, status string) bool {
	if !al.pendingExecApprovals.CompareAndDelete(token, p) {
		return false
	}
	p.decision <- status == "approved"
	if al.RuntimeEventBus() != nil {
		al.RuntimeEventBus().PublishNonBlocking(events.Event{
			Kind: events.KindAgentApprovalResolved,
			Source: events.Source{
				Component: "agent",
			},
			Scope:   events.Scope{SessionKey: p.item.SessionKey, ChatID: p.origin.ChatID},
			Payload: map[string]string{"token": token, "status": status},
		})
	}
	if notifier, ok := al.channel(p.origin.Channel).(channels.ApprovalResolvedCapable); ok {
		notifier.ApprovalResolved(p.origin.ChatID, token, status)
	}
	return true
}

// ApprovalTimeout implements approvalTimeoutOverrider: a person needs longer
// than the generic hook deadline to read a prompt and reply. It follows the
// current config, so a hot reload applies to the next request.
func (h *execUnknownCommandApprovalHook) ApprovalTimeout() time.Duration {
	if h == nil || h.agent == nil {
		return config.DefaultExecApprovalTimeoutSeconds * time.Second
	}
	cfg := h.agent.GetConfig()
	if cfg == nil {
		return config.DefaultExecApprovalTimeoutSeconds * time.Second
	}
	return time.Duration(cfg.Tools.Exec.GetApprovalTimeoutSeconds()) * time.Second
}

// ApproveTool implements ToolApprover. Known commands and non-run actions pass
// through untouched; only an unknown exec run reaches the interactive gate.
func (h *execUnknownCommandApprovalHook) ApproveTool(
	ctx context.Context,
	req *ToolApprovalRequest,
) (ApprovalDecision, error) {
	if h == nil || h.agent == nil || req == nil {
		return ApprovalDecision{Approved: true}, nil
	}
	if req.Tool != "exec" {
		return ApprovalDecision{Approved: true}, nil
	}
	action, _ := req.Arguments["action"].(string)
	if action != "" && action != "run" {
		return ApprovalDecision{Approved: true}, nil
	}
	command, _ := req.Arguments["command"].(string)
	command = strings.TrimSpace(command)
	if command == "" {
		return ApprovalDecision{Approved: true}, nil
	}

	cfg := h.agent.GetConfig()
	if cfg == nil {
		return ApprovalDecision{Reason: "configuration is unavailable"}, nil
	}
	policy := cfg.Tools.Exec.GetUnknownCommandPolicy()
	if policy == config.ExecUnknownCommandAllow {
		return ApprovalDecision{Approved: true}, nil
	}

	assessment, active := tools.AssessExecCommand(command, cfg)
	if !active || !assessment.Unknown {
		return ApprovalDecision{Approved: true}, nil
	}
	// A rejected or pattern-denied command is blocked by the exec guard itself,
	// which returns the precise error. Asking here would prompt for a command
	// that cannot run.
	if assessment.Reject || assessment.Denied {
		return ApprovalDecision{Approved: true}, nil
	}
	if policy == config.ExecUnknownCommandBlock {
		return ApprovalDecision{
			Reason: "unknown commands are blocked by tools.exec.unknown_command_policy",
		}, nil
	}
	// Agent Plugins 1.1.0 §7.3.6: a portable PreToolUse "allow" decision
	// satisfies discretionary permission without overriding policies or guards.
	if req.PortableHookAllowed {
		return ApprovalDecision{Approved: true}, nil
	}

	return h.ask(ctx, req, command, assessment.Reason)
}

// ask delivers an approval prompt to the originating user and waits for the
// matching reply. Every failure path denies the command: an unattended or
// unreachable user must not silently approve an unclassifiable command.
func (h *execUnknownCommandApprovalHook) ask(
	ctx context.Context,
	req *ToolApprovalRequest,
	command, reason string,
) (ApprovalDecision, error) {
	return h.requestUserApproval(ctx, req, approvalSpec{
		prompt: "an unknown exec command", subject: "unknown command", label: "Command", value: command, reason: reason,
	})
}

type approvalSpec struct{ prompt, subject, label, value, reason string }

func (h *execUnknownCommandApprovalHook) requestUserApproval(ctx context.Context, req *ToolApprovalRequest, spec approvalSpec) (ApprovalDecision, error) {
	command, reason := spec.value, spec.reason
	al := h.agent
	if !al.running.Load() {
		return ApprovalDecision{
			Reason: spec.subject + " requires approval, but no interactive user is available",
		}, nil
	}
	manager := al.getChannelManager()
	if manager == nil {
		return ApprovalDecision{
			Reason: spec.subject + " requires approval, but no channel is available",
		}, nil
	}
	if req.Context == nil || req.Context.Inbound == nil {
		return ApprovalDecision{
			Reason: spec.subject + " requires approval, but the request has no origin",
		}, nil
	}

	origin := *req.Context.Inbound
	if origin.Channel == "" || origin.ChatID == "" || origin.SenderID == "" ||
		origin.Channel == "system" || isAutomatedExecSender(origin.SenderID) {
		return ApprovalDecision{
			Reason: spec.subject + " requires approval, but no interactive user is available",
		}, nil
	}

	cfg := al.GetConfig()
	if req.Tool == "exec" && cfg != nil && !cfg.Tools.Exec.AllowRemote && !constants.IsInternalChannel(origin.Channel) {
		// The exec tool rejects remote runs before executing them, so there is
		// nothing for the user to approve.
		return ApprovalDecision{Approved: true}, nil
	}

	channel, ok := manager.GetChannel(origin.Channel)
	if !ok || !channel.IsRunning() {
		return ApprovalDecision{
			Reason: spec.subject + " requires approval, but its channel is not running",
		}, nil
	}

	deadline, ok := ctx.Deadline()
	if !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, h.ApprovalTimeout())
		defer cancel()
		deadline, _ = ctx.Deadline()
	}

	display, ok := formatExecApprovalCommand(command)
	if !ok {
		return ApprovalDecision{
			Reason: spec.subject + " is too long to display for approval",
		}, nil
	}

	var nonce [execApprovalTokenBytes]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return ApprovalDecision{Reason: "could not create an approval token"}, err
	}
	token := hex.EncodeToString(nonce[:])

	pending := &pendingExecApproval{
		origin:   origin,
		decision: make(chan bool, 1),
		expires:  deadline,
		ctx:      ctx,
		item: ExecApproval{
			Token: token, ToolCallID: req.ToolCallID, Command: display, Reason: reason,
			SessionKey: req.Meta.SessionKey, ExpiresAt: deadline,
		},
	}
	al.pendingExecApprovals.Store(token, pending)

	remaining := time.Until(deadline)
	if remaining < 0 {
		remaining = 0
	}
	reasonLine := ""
	if reason != "" {
		reasonLine = fmt.Sprintf("Reason: %s\n", reason)
	}
	message := fmt.Sprintf(
		"Approval required for %s.\n"+
			"Reply \"approve\" to run it or \"deny\" to cancel. "+
			"If more than one request is pending, reply \"approve %s\" or \"deny %s\" instead. "+
			"This request expires in %s.\n\n%s%s: %s",
		spec.prompt, token, token, remaining.Round(time.Second), reasonLine, spec.label, display,
	)
	outboundCtx := outboundContextFromInbound(
		req.Context.Inbound,
		origin.Channel,
		origin.ChatID,
		origin.MessageID,
	)
	if outboundCtx.Raw == nil {
		outboundCtx.Raw = make(map[string]string, 5)
	}
	outboundCtx.Raw[metadataKeyMessageKind] = messageKindApproval
	outboundCtx.Raw[metadataKeyApprovalToken] = token
	if req.ToolCallID != "" {
		outboundCtx.Raw[metadataKeyToolCallID] = req.ToolCallID
	}
	outboundCtx.Raw[metadataKeyApprovalCommand] = display
	outboundCtx.Raw[metadataKeyApprovalExpires] = strconv.FormatInt(deadline.UnixMilli(), 10)
	if reason != "" {
		outboundCtx.Raw[metadataKeyApprovalReason] = reason
	}

	if al.RuntimeEventBus() != nil {
		al.RuntimeEventBus().PublishNonBlocking(events.Event{
			Kind: events.KindAgentApprovalRequested,
			Source: events.Source{
				Component: "agent",
			},
			Scope:   events.Scope{SessionKey: req.Meta.SessionKey, ChatID: origin.ChatID},
			Payload: pending.item,
		})
	}
	sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err := manager.SendMessage(sendCtx, bus.OutboundMessage{
		Context:    outboundCtx,
		AgentID:    req.Meta.AgentID,
		SessionKey: req.Meta.SessionKey,
		Content:    message,
	})
	cancel()
	if err != nil {
		al.finishExecApproval(token, pending, approvalCanceled)
		logger.WarnCF("agent", "Failed to deliver approval prompt", map[string]any{
			"agent_id": req.Meta.AgentID,
			"channel":  origin.Channel,
			"error":    err.Error(),
		})
		return ApprovalDecision{Reason: "could not deliver the approval request"}, err
	}
	logger.InfoCF("agent", "User approval requested", map[string]any{
		"agent_id": req.Meta.AgentID,
		"channel":  origin.Channel,
		"chat_id":  origin.ChatID,
	})

	select {
	case approved := <-pending.decision:
		return spec.decision(approved), nil
	case <-ctx.Done():
		status := approvalCanceled
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			status = "expired"
		}
		if !al.finishExecApproval(token, pending, status) {
			return spec.decision(<-pending.decision), nil
		}
		if status == approvalCanceled {
			return ApprovalDecision{Reason: "approval cancelled"}, nil
		}
		al.sendApprovalNotice(
			ctx,
			origin,
			token, status,
			fmt.Sprintf("Approval request %s expired; the %s was denied.", token, spec.subject),
		)
		return ApprovalDecision{Reason: "approval expired or was canceled"}, nil
	}
}

func (spec approvalSpec) decision(approved bool) ApprovalDecision {
	if approved {
		return ApprovalDecision{Approved: true}
	}
	return ApprovalDecision{Reason: "user denied the " + spec.subject}
}

func isAutomatedExecSender(senderID string) bool {
	switch strings.ToLower(strings.TrimSpace(senderID)) {
	case "cron", "heartbeat", "system":
		return true
	default:
		return false
	}
}

func formatExecApprovalCommand(command string) (string, bool) {
	if len([]rune(command)) > maxExecApprovalCommandRunes {
		return "", false
	}
	return fmt.Sprintf("%q", command), true
}

// Bind a short reply to the approval visible at admission. If it expires
// while the reply waits in the inbox, it cannot decide a later request.
type approvalReply struct {
	action, token string
	pending       int
}

func (*approvalReply) Release() {} // Control messages do not occupy a session slot.

// matchExecApproval resolves a pending approval synchronously in memory and
// returns the operational reply text so callers on hot admission paths can
// deliver outbound notifications without head-of-line blocking.
func (al *AgentLoop) matchExecApproval(msg bus.InboundMessage) (bus.InboundContext, string, bool) {
	msg = bus.NormalizeInboundMessage(msg)
	reply, ok := msg.Reservation.(*approvalReply)
	if !ok && msg.Reservation == nil {
		reply = al.parseExecApprovalReply(msg)
	}
	if reply == nil {
		return bus.InboundContext{}, "", false
	}
	if reply.pending > 1 {
		return msg.Context, fmt.Sprintf(
			"%d approvals are pending; reply \"%s <token>\" with the token from the request.",
			reply.pending, reply.action,
		), true
	}
	return msg.Context, al.resolveApprovalReply(msg.Context, reply.token, reply.action), true
}

// Classification must not consume an approval before publication succeeds.
func (al *AgentLoop) parseExecApprovalReply(msg bus.InboundMessage) *approvalReply {
	parts := strings.Fields(strings.TrimSpace(msg.Content))
	if len(parts) == 0 {
		return nil
	}
	// Channel group triggers may leave a leading @mention in the text, so match
	// the trailing pair instead of requiring exactly two words. A lone word is
	// the short form, which avoids retyping the token on a phone.
	action, token := strings.ToLower(parts[0]), ""
	if len(parts) > 1 {
		action, token = strings.ToLower(parts[len(parts)-2]), strings.ToLower(parts[len(parts)-1])
	}
	if action != "approve" && action != "deny" && action != "/approve" && action != "/deny" {
		return nil
	}
	if token == "" {
		// The short form answers the only live request addressed to this user.
		// With none it is ordinary chat; with several the user must pick one.
		token, pending := al.soleExecApprovalToken(msg.Context)
		if pending == 0 {
			return nil
		}
		return &approvalReply{action: action, token: token, pending: pending}
	}
	if len(token) != execApprovalTokenBytes*2 {
		return nil
	}
	if decoded, err := hex.DecodeString(token); err != nil || len(decoded) != execApprovalTokenBytes {
		return nil
	}
	return &approvalReply{action: action, token: token}
}

func (al *AgentLoop) resolveApprovalReply(incoming bus.InboundContext, token, action string) string {
	response := "No pending approval for that token."
	if value, ok := al.pendingExecApprovals.Load(token); ok {
		pending, _ := value.(*pendingExecApproval)
		if pending == nil {
			al.pendingExecApprovals.Delete(token)
			return ""
		}
		origin := pending.origin
		unexpired := time.Now().Before(pending.expires)
		switch {
		case !unexpired:
			response = "That approval request has expired."
		case !sameExecRequester(origin, incoming):
			response = "Only the requesting user can answer this approval."
		default:
			approved := action == "approve" || action == "/approve"
			if al.answerExecApproval(token, pending, approved) {
				response = "Approval response received."
				logger.InfoCF("agent", "User approval answered", map[string]any{
					"channel":  origin.Channel,
					"chat_id":  origin.ChatID,
					"approved": approved,
				})
			}
		}
	}

	return response
}

// sameExecRequester reports whether both contexts identify the same user in the
// same conversation.
func sameExecRequester(a, b bus.InboundContext) bool {
	return a.Channel == b.Channel &&
		a.Account == b.Account &&
		a.ChatID == b.ChatID &&
		a.TopicID == b.TopicID &&
		a.SpaceID == b.SpaceID &&
		a.SenderID == b.SenderID
}

// soleExecApprovalToken returns the token of a live request addressed to
// requester and how many such requests exist. The token is only meaningful when
// the count is exactly one.
func (al *AgentLoop) soleExecApprovalToken(requester bus.InboundContext) (string, int) {
	var token string
	var count int
	now := time.Now()
	al.pendingExecApprovals.Range(func(key, value any) bool {
		pending, _ := value.(*pendingExecApproval)
		if pending != nil && now.Before(pending.expires) && sameExecRequester(pending.origin, requester) {
			token, _ = key.(string)
			count++
		}
		return true
	})
	return token, count
}

// sendExecApprovalReply delivers a short operational reply to the requester
// without letting it enter the LLM conversation.
func (al *AgentLoop) sendExecApprovalReply(ctx context.Context, origin bus.InboundContext, content string) {
	al.sendApprovalNotice(ctx, origin, "", "", content)
}

func (al *AgentLoop) sendApprovalNotice(ctx context.Context, origin bus.InboundContext, token, status, content string) {
	if strings.TrimSpace(content) == "" {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	outboundCtx := origin
	outboundCtx.Raw = maps.Clone(origin.Raw)
	if outboundCtx.Raw == nil {
		outboundCtx.Raw = make(map[string]string, 1)
	}
	outboundCtx.Raw[metadataKeyMessageKind] = messageKindApprovalNotice
	if token != "" {
		outboundCtx.Raw[metadataKeyApprovalToken] = token
		outboundCtx.Raw[metadataKeyApprovalStatus] = status
	}

	msg := bus.OutboundMessage{Context: outboundCtx, Content: content}
	if manager := al.getChannelManager(); manager != nil {
		if err := manager.SendMessage(sendCtx, msg); err == nil {
			return
		}
	}
	if al.bus != nil {
		_ = al.bus.PublishOutbound(sendCtx, msg)
	}
}
