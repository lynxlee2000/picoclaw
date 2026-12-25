package store

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// ApplyControlEvent merges the event immediately. REST refreshes run only for
// events that affect the session list.
func (s *AppStore) ApplyControlEvent(id string, event protocol.ControlEvent) {
	s.mu.Lock()
	node := s.nodeLocked(id)
	applied := node != nil && node.ctx.Err() == nil && s.applyControlEventLocked(node, event)
	s.mu.Unlock()
	if applied {
		s.notify()
	}
}

func (s *AppStore) applyEventFrame(node *gatewayState, frame protocol.EventFrame) {
	s.mu.Lock()
	if node.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	changed := false
	// A gap can hide the last audio event or a settings change. Invalidate
	// before notifying so no old progress is replayed over the new read.
	resyncSettings := func() {
		node.Audio = nil
		node.SettingsEpoch++
		changed = node.ID == s.activeID
	}
	switch frame.Type {
	case "hello":
		if node.Info.GatewayID == "" {
			node.Info.GatewayID = frame.GatewayID
		}
		if node.seenHello {
			resyncSettings()
		}
		node.seenHello = true
		node.lastHello = &frame
		s.queueRefreshLocked(node, refreshFull)
	case "resync_required":
		hello := node.lastHello
		node.lastHello = nil
		// A resync immediately after hello carries the same snapshot cursor.
		if hello == nil || hello.Epoch != frame.Epoch || hello.CurrentSeq != frame.CurrentSeq {
			resyncSettings()
			s.queueRefreshLocked(node, refreshFull)
		}
	case "event":
		node.lastHello = nil
		if frame.Event != nil {
			changed = s.applyControlEventLocked(node, *frame.Event)
		}
	}
	s.mu.Unlock()
	if changed {
		s.notify()
	}
}

// A known storage key takes precedence over a display address. New chats
// can learn their key from an event addressed to their socket.
func (chat *conversation) matchesEvent(node *gatewayState, scope eventScope) bool {
	if chat == nil || chat.gateway != node {
		return false
	}
	if chat.session.Key != "" && scope.SessionKey != "" {
		return chat.session.Key == scope.SessionKey
	}
	return (scope.Channel == "" || scope.Channel == chat.session.Channel) &&
		chat.session.ChatID != "" && chat.session.ChatID == picoChatID(scope.ChatID)
}

func (s *AppStore) applyControlEventLocked(node *gatewayState, event protocol.ControlEvent) bool {
	if event.Kind == "control.config.updated" || event.Kind == "control.skills.updated" ||
		event.Kind == "control.device.paired" || event.Kind == "control.device.revoked" {
		var change struct {
			NeedsModel *bool `json:"needs_model"`
		}
		if json.Unmarshal(event.Payload, &change) == nil && change.NeedsModel != nil {
			node.Info.NeedsModel = *change.NeedsModel
			node.needsModelRev++
		}
		node.SettingsEpoch++
		if protocol.IsFeedEvent(event.Kind) {
			node.Feed = mergeFeed([]FeedEntry{FormatFeedEntry(node.SavedGateway, event)}, node.Feed)
			return true
		}
		return node.ID == s.activeID
	}
	if event.Kind == protocol.AudioModelEvent {
		var model protocol.AudioModel
		if json.Unmarshal(event.Payload, &model) != nil || model.ID == "" {
			return false
		}
		// Publish a new immutable value per event. Settings uses its identity
		// to distinguish a new event from an unrelated store notification.
		node.Audio = &model
		return node.ID == s.activeID
	}
	var scope eventScope
	_ = json.Unmarshal(event.Scope, &scope)
	active := s.chat.matchesEvent(node, scope)
	if active && s.chat.session.Key == "" && scope.SessionKey != "" {
		s.chat.session.Key = scope.SessionKey
	}
	switch event.Kind {
	case "agent.approval.requested":
		var approval protocol.Approval
		if json.Unmarshal(event.Payload, &approval) == nil && approval.Token != "" {
			approval.SessionKey = firstText(approval.SessionKey, scope.SessionKey)
			status := node.trackApproval(approval)
			// Some Gateways put the key only in the approval itself.
			if approval.SessionKey != "" {
				active = s.chat != nil && s.chat.gateway == node && approval.SessionKey == s.chat.session.Key
			}
			if active {
				s.chat.applyApprovalCard(approvalUpdate{approval: approval, status: status}, event.Time)
			}
		}
	case "agent.approval.resolved":
		var resolved struct{ Token, Status string }
		if json.Unmarshal(event.Payload, &resolved) == nil {
			s.resolveApprovalLocked(node, resolved.Token, resolved.Status)
		}
	case protocol.SteeringInjectedEvent:
		var payload protocol.SteeringInjected
		if active && json.Unmarshal(event.Payload, &payload) == nil && payload.TurnID != "" {
			s.chat.applySteering(payload, event.Time)
		}
	}
	if strings.HasPrefix(event.Kind, "control.session.") || event.Kind == "agent.turn.end" {
		if event.Kind == "control.session.deleted" {
			var payload struct{ Key string }
			_ = json.Unmarshal(event.Payload, &payload)
			if payload.Key != "" {
				s.removeSessionLocked(node, payload.Key)
			}
		}
		s.refreshSessionsLocked(node)
	}
	if protocol.IsFeedEvent(event.Kind) {
		node.Feed = mergeFeed([]FeedEntry{FormatFeedEntry(node.SavedGateway, event)}, node.Feed)
		return true
	}
	return active || event.Kind == "agent.approval.resolved" || event.Kind == "control.session.deleted"
}

func mergeFeed(older, newer []FeedEntry) []FeedEntry {
	merged := make([]FeedEntry, 0, len(older)+len(newer))
	seen := make(map[string]bool, cap(merged))
	for _, list := range [][]FeedEntry{newer, older} {
		for _, entry := range list {
			if entry.ID == "" || !seen[entry.ID] {
				merged = append(merged, entry)
				seen[entry.ID] = true
			}
		}
	}
	slices.SortStableFunc(merged, func(a, b FeedEntry) int { return b.Time.Compare(a.Time) })
	return merged[:min(feedLimit, len(merged))]
}

// The Gateway inbox is shared. Only the caller knows which conversation owns a card.
func (node *gatewayState) trackApproval(approval protocol.Approval) string {
	status := node.resolved[approval.Token]
	if status == "" {
		putApproval(&node.Approvals, approval)
		if node.approvalChanges != nil {
			node.approvalChanges[approval.Token] = approvalChange{approval: approval}
		}
	}
	return status
}

func putApproval(items *[]protocol.Approval, approval protocol.Approval) {
	for i, item := range *items {
		if item.Token != approval.Token {
			continue
		}
		approval.ToolCallID = firstText(approval.ToolCallID, item.ToolCallID)
		approval.Command = firstText(approval.Command, item.Command)
		approval.Reason = firstText(approval.Reason, item.Reason)
		approval.SessionKey = firstText(approval.SessionKey, item.SessionKey)
		if approval.ExpiresAt.IsZero() {
			approval.ExpiresAt = item.ExpiresAt
		}
		(*items)[i] = approval
		return
	}
	*items = append(*items, approval)
}

func validApprovalStatus(status string) bool {
	switch status {
	case "approved", "denied", "expired", "cancelled":
		return true
	default:
		return false
	}
}

func (s *AppStore) resolveApprovalLocked(node *gatewayState, token, status string) {
	if token == "" || !validApprovalStatus(status) {
		return
	}
	// Control events can replay an older request after the Pico resolution.
	if node.resolved == nil {
		node.resolved = make(map[string]string)
	}
	if node.resolved[token] == "" {
		node.resolvedTokens = append(node.resolvedTokens, token)
		if len(node.resolvedTokens) > feedLimit {
			delete(node.resolved, node.resolvedTokens[0])
			node.resolvedTokens = node.resolvedTokens[1:]
		}
	}
	node.resolved[token] = status
	node.Approvals = slices.DeleteFunc(node.Approvals, func(x protocol.Approval) bool { return x.Token == token })
	if node.approvalChanges != nil {
		node.approvalChanges[token] = approvalChange{status: status}
	}
	if s.chat != nil && s.chat.gateway == node {
		s.chat.resolveApproval(token, status)
	}
	for _, chat := range node.sending {
		chat.resolveApproval(token, status)
	}
}

func (chat *conversation) applySteering(payload protocol.SteeringInjected, at time.Time) {
	for pos, id := range payload.MessageIDs {
		if i := chat.index(id); i >= 0 && chat.messages[i].Kind == "user" {
			row := chat.edit(i)
			row.TurnID = payload.TurnID
			row.Queued, row.Steered = false, pos >= payload.InitialCount
			// Segment boundaries and run completion must use the same clock.
			if row.Steered && !at.IsZero() {
				row.CreatedAt = at
			}
		}
	}
}
