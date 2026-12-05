package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (s *AppStore) ApplyPicoFrame(frame protocol.PicoFrame) {
	s.mu.Lock()
	chat := s.chat
	if chat != nil && chat.ctx.Err() == nil {
		s.applyPicoFrameLocked(chat, frame)
	}
	s.mu.Unlock()
	if chat != nil {
		s.notify()
	}
}

func (s *AppStore) applyPicoFrameLocked(chat *conversation, frame protocol.PicoFrame) {
	if frame.SessionID != "" && picoChatID(frame.SessionID) != chat.session.ChatID {
		return
	}
	p := frame.Payload
	created := timestamp(p["timestamp"])
	if created.IsZero() {
		created = time.Now()
	}
	chat.applyUsage(p, frame.Type == "context.usage")
	switch frame.Type {
	case "typing.start":
		if !chat.typing {
			chat.turnStart = len(chat.messages)
			chat.turn++
		}
		chat.typing = true
	case "typing.stop":
		chat.finishTurn(false)
	case "context.usage":
	case "session.compaction":
		chat.applyCompaction(text(p, "phase"), frame.ID, created)
	case "approval.resolved":
		s.resolveApprovalLocked(chat.gateway, text(p, "token"), text(p, "status"))
	case "message.ack":
		id := firstText(text(p, "client_msg_id"), frame.ID)
		if i := findMessage(chat.messages, id); i >= 0 {
			chat.messages[i].Queued, chat.messages[i].Done = false, true
		}
	case "error":
		errText := firstText(text(p, "message"), text(p, "code"), "Gateway chat error")
		chat.err = errors.New(errText)
		if i := findMessage(chat.messages, text(p, "request_id")); i >= 0 {
			chat.messages[i].Queued, chat.messages[i].Done, chat.messages[i].Stopped = false, true, true
		}
	case "message.delete":
		chat.deleteMessage(firstText(text(p, "message_id"), frame.ID))
	case "message.create", "message.update", "media.create",
		"tool_calls", "tool_result", "tool_feedback", "thought", "model_failover", "approval", "artifact", "voice":
		s.applyPicoMessageLocked(chat, frame, created)
	}
}

func (s *AppStore) applyPicoMessageLocked(chat *conversation, frame protocol.PicoFrame, created time.Time) {
	p := frame.Payload
	id := firstText(text(p, "message_id"), frame.ID)
	kind := text(p, "kind")
	if kind == "" {
		switch frame.Type {
		case "message.create", "message.update", "media.create":
			if flag(p, "thought") {
				kind = "thought"
			}
		default:
			kind = frame.Type
		}
	}
	i := chat.findWireMessage(id)
	if kind == "" && i >= 0 {
		previous := chat.messages[i]
		kind = previous.Kind
		if previous.ToolCard != nil {
			switch {
			case flag(p, "final") && previous.Tag == "tool_feedback":
				chat.setToolState(i, "done")
				chat.messages[i].ID = "feedback:" + id
				chat.renameActivity(id, chat.messages[i].ID)
				kind, i = "assistant", -1
			default:
				kind = previous.Tag
			}
		}
	}
	if kind == "" {
		kind = firstText(text(p, "role"), "assistant")
	}
	switch kind {
	case "tool_calls", "tool_result", "tool_feedback":
		chat.applyToolFrame(kind, id, p, created)
	case "approval":
		raw := object(p, "approval")
		if raw == nil {
			raw = p
		}
		approval := protocol.Approval{
			Token: text(raw, "token"), Command: text(raw, "command"), Reason: text(raw, "reason"),
			SessionKey: chat.session.Key, ExpiresAt: timestamp(raw["expires_at"]),
		}
		if approval.Token != "" {
			s.applyApprovalLocked(chat.gateway, approval, true, created)
			chat.applyApprovalCard(approval, chat.gateway.resolved[approval.Token], id, text(p, "content"), created)
		} else {
			chat.applyApprovalCard(approval, "", id, text(p, "content"), created)
		}
	case "model_failover", "failover":
		i = chat.ensureMessage(i, id, "failover", created)
		m := &chat.messages[i]
		m.Text, m.Done = text(p, "content"), true
		raw := object(p, "model_failover")
		if raw == nil {
			raw = p
		}
		info, _ := decodeValue[FailoverInfo](raw)
		m.FailoverInfo = &info
	case "thought":
		i = chat.ensureMessage(i, id, kind, created)
		m := &chat.messages[i]
		m.Text = text(p, "content")
		m.Done = m.Done || flag(p, "final") || flag(p, "done")
		state := "run"
		if m.Done {
			state = "done"
		}
		chat.upsertActivity(ActivityStep{ID: m.ID, Kind: kind, Title: "Thought", Time: created, State: state, Output: m.Text})
	default:
		i = chat.ensureMessage(i, id, kind, created)
		m := &chat.messages[i]
		if content, ok := p["content"].(string); ok {
			m.Text = content
		}
		if tag, ok := p["tag"].(string); ok {
			m.Tag = tag
		}
		m.Done = m.Done || flag(p, "final") || flag(p, "done") || flag(p, "stopped") || frame.Type == "media.create" ||
			kind == "artifact" || kind == "voice" || kind == "user"
		m.Stopped = m.Stopped || flag(p, "stopped")
		m.Queued = m.Queued || flag(p, "queued")
		m.Steered = m.Steered || flag(p, "steered")
		if usage, ok := usageMeta(p); ok {
			m.UsageMeta = &usage
		}
		chat.applyMedia(m, p, frame.Type == "media.create")
	}
}

func (chat *conversation) ensureMessage(index int, id, kind string, created time.Time) int {
	if index >= 0 {
		return index
	}
	if id == "" {
		id = fmt.Sprintf("local:%d", len(chat.history)+len(chat.messages))
	}
	chat.messages = append(chat.messages, ChatMessage{ID: id, Kind: kind, CreatedAt: created})
	return len(chat.messages) - 1
}

func findMessage(messages []ChatMessage, id string) int {
	if id == "" {
		return -1
	}
	return slices.IndexFunc(messages, func(m ChatMessage) bool { return m.ID == id })
}

func (chat *conversation) deleteMessage(id string) {
	i := findMessage(chat.messages, id)
	if i < 0 {
		for j, m := range chat.messages {
			if m.ToolCard != nil && m.ToolCard.MessageID == id {
				chat.setToolState(j, "done")
			}
		}
		return
	}
	if chat.messages[i].ToolCard != nil {
		chat.setToolState(i, "done")
		return
	}
	if chat.messages[i].Kind == "thought" {
		chat.finishActivity(id, "stopped")
	}
	if i < chat.turnStart {
		chat.turnStart--
	}
	chat.messages = slices.Delete(chat.messages, i, i+1)
}

func (chat *conversation) finishTurn(stopped bool) {
	chat.typing, chat.usage.Compacting = false, false
	state := "done"
	if stopped {
		state = "stopped"
	}
	for i := chat.turnStart; i < len(chat.messages); i++ {
		m := &chat.messages[i]
		switch m.Kind {
		case "thought", "assistant":
			m.Done, m.Stopped = true, m.Stopped || stopped
		case "tool":
			if m.ToolCard != nil && m.ToolCard.State == "run" {
				chat.setToolState(i, state)
			}
		}
	}
	for i, step := range chat.activity {
		if step.State == "run" && step.Kind != "approval" {
			chat.activity[i].State = state
		}
	}
}

type toolCall struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Input    string `json:"input"`
	Output   string `json:"output"`
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
	Arguments json.RawMessage `json:"arguments"`
}

func (chat *conversation) applyToolFrame(kind, messageID string, p map[string]any, created time.Time) {
	if kind == "tool_calls" {
		calls, _ := decodeValue[[]toolCall](p["tool_calls"])
		if len(calls) > 0 {
			for i, call := range calls {
				id := call.ID
				if id == "" && i > 0 {
					id = fmt.Sprintf("%s:%d", messageID, i)
				}
				args := firstText(jsonText(call.Function.Arguments), jsonText(call.Arguments), call.Input)
				chat.applyToolCard(kind, messageID, id, firstText(call.Function.Name, call.Name),
					args, firstText(call.Output, text(p, "content")), filePath(args), "run", created)
			}
			return
		}
	}
	state := "run"
	if kind == "tool_result" || flag(p, "final") || flag(p, "done") {
		state = "done"
	}
	switch {
	case flag(p, "stopped") || text(p, "state") == "stopped":
		state = "stopped"
	case flag(p, "denied") || text(p, "state") == "denied":
		state = "denied"
	case flag(p, "running") || text(p, "state") == "run" || text(p, "state") == "running":
		state = "run"
	}
	if final, present := p["final"].(bool); present && !final && kind == "tool_result" && state == "done" {
		state = "run"
	}
	args := firstText(text(p, "arguments"), text(p, "args"))
	chat.applyToolCard(kind, messageID, text(p, "tool_call_id"), firstText(text(p, "tool_name"), text(p, "name")),
		args, firstText(text(p, "content"), text(p, "output")),
		firstText(text(p, "file_path"), text(p, "path"), filePath(args)), state, created)
}

func (chat *conversation) applyToolCard(kind, messageID, callID, name, args, output, path, state string, created time.Time) {
	i := slices.IndexFunc(chat.messages, func(m ChatMessage) bool {
		card := m.ToolCard
		if card == nil {
			return false
		}
		if callID != "" && card.CallID != "" {
			return card.CallID == callID
		}
		return messageID != "" && card.MessageID == messageID
	})
	id := messageID
	if callID != "" {
		id = "tool:" + callID
	}
	if i < 0 && findMessage(chat.messages, id) >= 0 {
		id = ""
	}
	i = chat.ensureMessage(i, id, "tool", created)
	m := &chat.messages[i]
	if m.ToolCard == nil {
		m.ToolCard = &ToolCard{}
	}
	card := m.ToolCard
	card.CallID = firstText(callID, card.CallID)
	// Keep the latest wire ID so updates that omit tool_call_id still match.
	card.MessageID = firstText(messageID, card.MessageID)
	card.Name = firstText(name, card.Name)
	card.Args = firstText(args, card.Args)
	card.Output = firstText(output, card.Output)
	card.FilePath = firstText(path, card.FilePath)
	m.Tag, m.Text = kind, card.Output
	card.State, m.Done, m.Stopped = state, state != "run", state == "stopped"
	title := firstText(card.Name, "Tool activity")
	chat.upsertActivity(ActivityStep{
		ID: m.ID, Kind: m.Kind, Title: title, Time: created, State: state,
		Args: card.Args, Output: card.Output, FilePath: card.FilePath,
	})
}

func (chat *conversation) findWireMessage(id string) int {
	if i := findMessage(chat.messages, id); i >= 0 {
		return i
	}
	if id != "" {
		return slices.IndexFunc(chat.messages, func(m ChatMessage) bool {
			return m.ToolCard != nil && m.ToolCard.MessageID == id
		})
	}
	return -1
}

func (chat *conversation) setToolState(i int, state string) {
	m := &chat.messages[i]
	m.ToolCard.State, m.Done, m.Stopped = state, state != "run", state == "stopped"
	chat.finishActivity(m.ID, state)
}

func (chat *conversation) upsertActivity(step ActivityStep) {
	i := slices.IndexFunc(chat.activity, func(item ActivityStep) bool { return item.ID == step.ID })
	if i < 0 {
		chat.activity = append(chat.activity, step)
		return
	}
	step.Time = chat.activity[i].Time
	chat.activity[i] = step
}

func (chat *conversation) renameActivity(id, next string) {
	if i := slices.IndexFunc(chat.activity, func(item ActivityStep) bool { return item.ID == id }); i >= 0 {
		chat.activity[i].ID = next
	}
}

func (chat *conversation) finishActivity(id, state string) {
	if i := slices.IndexFunc(chat.activity, func(item ActivityStep) bool { return item.ID == id }); i >= 0 {
		chat.activity[i].State = state
	}
}

func (chat *conversation) showPendingApprovals() {
	for _, approval := range chat.gateway.Approvals {
		if approval.SessionKey != "" && approval.SessionKey == chat.session.Key {
			chat.applyApprovalCard(approval, "", "", "", time.Now())
		}
	}
}

func (chat *conversation) applyApprovalCard(approval protocol.Approval, status, id, content string, created time.Time) {
	i := slices.IndexFunc(chat.messages, func(m ChatMessage) bool {
		return m.ApprovalCard != nil && approval.Token != "" && m.ApprovalCard.Token == approval.Token
	})
	if i < 0 {
		if id == "" && approval.Token != "" {
			id = "approval:" + approval.Token
		}
		i = chat.ensureMessage(findMessage(chat.messages, id), id, "approval", created)
	}
	m := &chat.messages[i]
	card := m.ApprovalCard
	if card == nil {
		card = &ApprovalCard{}
		m.ApprovalCard = card
	}
	card.Approval.Token = firstText(approval.Token, card.Token)
	card.Approval.Command = firstText(approval.Command, card.Command)
	card.Approval.Reason = firstText(approval.Reason, card.Reason)
	card.Approval.SessionKey = firstText(approval.SessionKey, card.SessionKey)
	if !approval.ExpiresAt.IsZero() {
		card.Approval.ExpiresAt = approval.ExpiresAt
	}
	card.Status = firstText(status, card.Status, "pending")
	m.Text = firstText(content, m.Text, card.Command)
	m.Done = card.Status != "pending"
	m.Stopped = card.Status == "expired" || card.Status == "cancelled"
	chat.upsertActivity(ActivityStep{
		ID: m.ID, Kind: m.Kind, Title: "Approval requested", Time: created,
		State: approvalActivityState(card.Status), Args: card.Command, Output: card.Reason,
	})
}

func (chat *conversation) resolveApproval(token, status string) {
	for i := range chat.messages {
		m := &chat.messages[i]
		if m.ApprovalCard != nil && m.ApprovalCard.Token == token {
			m.ApprovalCard.Status = status
			m.Done, m.Stopped = true, status == "expired" || status == "cancelled"
			chat.finishActivity(m.ID, approvalActivityState(status))
		}
	}
}

func approvalActivityState(status string) string {
	switch status {
	case "approved":
		return "done"
	case "denied":
		return "denied"
	case "expired", "cancelled":
		return "stopped"
	default:
		return "run"
	}
}

func (chat *conversation) applyCompaction(phase, id string, created time.Time) {
	const kind = "compaction"
	switch phase {
	case "running":
		if !chat.usage.Compacting {
			chat.compactionID = firstText(id, fmt.Sprintf("compaction:%d", created.UnixNano()))
		}
		chat.usage.Compacting = true
		chat.upsertActivity(ActivityStep{ID: chat.compactionID, Kind: kind, Title: "Compacting context", Time: created, State: "run"})
	case "completed":
		chat.usage.Compacting = false
		id = firstText(chat.compactionID, id, fmt.Sprintf("compaction:%d", created.UnixNano()))
		chat.upsertActivity(ActivityStep{ID: id, Kind: kind, Title: "Context compacted", Time: created, State: "done"})
		chat.compactionID = ""
	case "idle":
		chat.usage.Compacting = false
		chat.finishActivity(chat.compactionID, "done")
		chat.compactionID = ""
	}
}

func (chat *conversation) applyMedia(m *ChatMessage, p map[string]any, mediaFrame bool) {
	attachments, _ := decodeValue[[]protocol.Attachment](p["attachments"])
	if mediaFrame {
		if ref := text(p, "url"); ref != "" {
			attachments = append(attachments, protocol.Attachment{
				Type: firstText(text(p, "type"), text(p, "media_type")), Filename: text(p, "filename"), URL: ref,
			})
		}
	}
	for _, item := range attachments {
		if item.URL == "" || slices.ContainsFunc(m.Media, func(existing protocol.Attachment) bool { return existing.URL == item.URL }) {
			continue
		}
		m.Media = append(m.Media, item)
		if m.Text == "" && m.Kind == "assistant" {
			switch item.Type {
			case "audio", "voice":
				m.Kind, m.Done = "voice", true
			case "file", "artifact":
				m.Kind, m.Done = "artifact", true
			}
		}
	}
	if len(attachments) > 0 && mediaFrame {
		m.Done = true
	}
	if m.Kind == "artifact" {
		artifact := &ArtifactCard{
			Title: text(p, "title"), FilePath: firstText(text(p, "file_path"), text(p, "path")),
			URL: text(p, "url"), MIMEType: text(p, "content_type"),
		}
		if len(m.Media) > 0 {
			artifact.Title = firstText(artifact.Title, m.Media[0].Filename)
			artifact.URL = firstText(artifact.URL, m.Media[0].URL)
		}
		if artifact.Title != "" || artifact.URL != "" || artifact.FilePath != "" {
			m.ArtifactCard = artifact
		}
	}
}

func usageMeta(p map[string]any) (UsageMeta, bool) {
	result, ok := decodeValue[UsageMeta](p["usage"])
	result.Model = firstText(text(p, "model_name"), result.Model)
	return result, ok
}

func (chat *conversation) applyUsage(p map[string]any, standalone bool) {
	b := object(p, "context_usage")
	if b == nil && standalone {
		b = p
	}
	u := &chat.usage
	if b != nil {
		fields := []struct {
			value *int
			keys  []string
		}{
			{&u.Percent, []string{"used_percent", "percent"}},
			{&u.UsedTokens, []string{"used_tokens"}},
			{&u.TotalTokens, []string{"total_tokens"}},
			{&u.InputTokens, []string{"input_tokens"}},
			{&u.OutputTokens, []string{"output_tokens"}},
		}
		for _, field := range fields {
			for _, key := range field.keys {
				if value, ok := number(b[key]); ok {
					*field.value = int(value)
					break
				}
			}
		}
		for key, target := range map[string]*float64{
			"cost_usd": &u.CostUSD, "cache_hit_pct": &u.CacheHitPct, "tokens_per_sec": &u.TokensPerSec,
		} {
			if value, ok := number(b[key]); ok {
				*target = value
			}
		}
		u.Model = firstText(text(b, "model"), text(b, "model_name"), u.Model)
	}
	u.Model = firstText(text(p, "model_name"), u.Model)
	if usage, ok := usageMeta(p); ok {
		u.InputTokens, u.OutputTokens, u.CostUSD = usage.InputTokens, usage.OutputTokens, usage.CostUSD
		if usage.InputTokens > 0 {
			u.CacheHitPct = 100 * float64(usage.CacheReadTokens) / float64(usage.InputTokens)
		}
		if usage.DurationMS > 0 && usage.OutputTokens > 0 {
			u.TokensPerSec = 1000 * float64(usage.OutputTokens) / float64(usage.DurationMS)
		}
		u.Model = firstText(usage.Model, u.Model)
	}
}

func decodeValue[T any](value any) (out T, ok bool) {
	if value == nil {
		return out, false
	}
	if typed, ok := value.(T); ok {
		return typed, true
	}
	data, err := json.Marshal(value)
	if err != nil || json.Unmarshal(data, &out) != nil {
		return out, false
	}
	return out, true
}

func object(p map[string]any, key string) map[string]any {
	value, _ := decodeValue[map[string]any](p[key])
	return value
}

func text(p map[string]any, key string) string {
	s, _ := p[key].(string)
	return s
}

func flag(p map[string]any, key string) bool {
	v, _ := p[key].(bool)
	return v
}

func number(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func timestamp(value any) time.Time {
	if ts, ok := value.(time.Time); ok {
		return ts
	}
	if s, ok := value.(string); ok {
		ts, _ := time.Parse(time.RFC3339Nano, s)
		return ts
	}
	if millis, ok := number(value); ok && millis > 0 {
		return time.UnixMilli(int64(millis))
	}
	return time.Time{}
}

func jsonText(value json.RawMessage) string {
	if len(value) == 0 || string(value) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(value, &s) == nil {
		return s
	}
	return string(value)
}

func filePath(args string) string {
	if !strings.HasPrefix(strings.TrimSpace(args), "{") {
		return ""
	}
	var fields struct {
		Path     string `json:"path"`
		FilePath string `json:"file_path"`
	}
	if json.Unmarshal([]byte(args), &fields) != nil {
		return ""
	}
	return firstText(fields.Path, fields.FilePath)
}
