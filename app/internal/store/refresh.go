package store

import (
	"errors"
	"slices"
	"sync"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type refreshMode uint8

const (
	refreshSessions refreshMode = iota + 1
	refreshFull
)

func (s *AppStore) RefreshAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, node := range s.nodes {
		s.queueRefreshLocked(node, refreshFull)
	}
}

func (s *AppStore) refreshSessionsLocked(node *gatewayState) {
	node.sessionRevision++
	s.queueRefreshLocked(node, refreshSessions)
}

func (s *AppStore) queueRefreshLocked(node *gatewayState, mode refreshMode) {
	if node.ctx.Err() != nil {
		return
	}
	if node.refreshing {
		node.nextRefresh = max(node.nextRefresh, mode)
		return
	}
	node.refreshing = true
	if mode == refreshFull {
		node.approvalChanges = make(map[string]approvalChange)
	}
	go s.refresh(node, mode, node.sessionRevision, node.needsModelRev)
}

func (s *AppStore) refresh(node *gatewayState, mode refreshMode, sessionRevision, needsModelRev uint64) {
	var sessions []protocol.SessionSummary
	var feed []protocol.ControlEvent
	var approvals []protocol.Approval
	var sessionErr, feedErr, approvalErr, infoErr error
	var info protocol.GatewayInfo
	var jobs sync.WaitGroup
	if mode == refreshFull {
		jobs.Go(func() { info, infoErr = node.client.Info(node.ctx) })
		jobs.Go(func() { feed, feedErr = node.client.ListFeed(node.ctx, feedLimit, "") })
		jobs.Go(func() { approvals, approvalErr = node.client.ListApprovals(node.ctx) })
	}
	sessions, sessionErr = node.client.ListSessions(node.ctx, 500)
	jobs.Wait()

	s.mu.Lock()
	if node.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	if sessionErr == nil && node.sessionRevision == sessionRevision {
		node.Sessions = sessions
		s.matchActiveSessionLocked(node)
	}
	var updatedGateway *SavedGateway
	if mode == refreshFull {
		if infoErr == nil {
			if node.needsModelRev != needsModelRev {
				info.NeedsModel = node.Info.NeedsModel
			}
			node.Info = info
			if len(info.Routes) > 0 {
				merged := protocol.MergeRoutes(node.SavedGateway.Routes, info.Routes)
				if !slices.Equal(node.SavedGateway.Routes, merged) {
					node.SavedGateway.Routes = merged
					copySaved := node.SavedGateway
					updatedGateway = &copySaved
				}
			}
		}
		if feedErr == nil {
			entries := make([]FeedEntry, 0, len(feed))
			for _, e := range feed {
				entries = append(entries, FormatFeedEntry(node.SavedGateway, e))
			}
			node.Feed = mergeFeed(entries, node.Feed)
		}
		if approvalErr == nil {
			s.applyApprovalSnapshotLocked(node, approvals)
		}
		node.approvalChanges = nil
	}
	if err := errors.Join(infoErr, sessionErr, feedErr, approvalErr); err != nil || node.Connected {
		node.Error = err
	}
	node.refreshing = false
	if next := node.nextRefresh; next != 0 {
		node.nextRefresh = 0
		s.queueRefreshLocked(node, next)
	}
	s.mu.Unlock()
	if updatedGateway != nil {
		_ = s.persistGatewayRoutes(updatedGateway.ID)
	}
	s.notify()
}

func (s *AppStore) applyApprovalSnapshotLocked(node *gatewayState, items []protocol.Approval) {
	node.Approvals = nil
	for _, approval := range items {
		if node.resolved[approval.Token] == "" && node.approvalChanges[approval.Token].status == "" {
			putApproval(&node.Approvals, approval)
		}
	}
	for token, change := range node.approvalChanges {
		if change.status == "" && node.resolved[token] == "" {
			putApproval(&node.Approvals, change.approval)
		}
	}
	if s.chat != nil && s.chat.gateway == node {
		s.chat.showPendingApprovals()
	}
}

func (s *AppStore) matchActiveSessionLocked(node *gatewayState) {
	if s.chat == nil || s.chat.gateway != node || s.chat.session.ChatID == "" || s.chat.history.opening() {
		return
	}
	for _, session := range node.Sessions {
		if session.IsPico() && picoChatID(session.ChatID) == s.chat.session.ChatID &&
			(s.chat.session.Key == "" || s.chat.session.Key == session.Key) {
			s.chat.session = session
			s.chat.session.ChatID = picoChatID(session.ChatID)
			return
		}
	}
}
