package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

const (
	historyPageSize = 100
	historyMaxPage  = 500
)

type historyMode uint8

const (
	historyIdle historyMode = iota
	historyInitial
	historyRefresh
	historyEarlier
)

// One immutable request owns the cursor it started with. Replacing the
// connection invalidates both the request and its in-flight row changes.
type historyRequest struct {
	epoch         string
	before, limit int
	cancel        context.CancelFunc
}

type historyWindow struct {
	epoch         string
	before, limit int
	request       *historyRequest
	failure       error
	mode          historyMode
}

func (h historyWindow) opening() bool { return h.mode == historyInitial && h.failure == nil }

func (chat *conversation) stopHistory() {
	if req := chat.history.request; req != nil {
		req.cancel()
		chat.history.request = nil
		chat.edits = nil
	}
}

// LoadEarlierHistory keeps the current window usable while the previous
// page is being read. Repeated clicks share the same request.
func (s *AppStore) LoadEarlierHistory() {
	s.mu.Lock()
	chat := s.chat
	if chat == nil || chat.history.before == 0 || chat.history.request != nil {
		s.mu.Unlock()
		return
	}
	s.requestHistoryLocked(chat, historyEarlier)
	s.mu.Unlock()
	s.notify()
}

func (s *AppStore) RetryHistory() {
	s.mu.Lock()
	chat := s.chat
	if chat == nil || chat.history.failure == nil || chat.history.request != nil {
		s.mu.Unlock()
		return
	}
	s.requestHistoryLocked(chat, chat.history.mode)
	s.mu.Unlock()
	s.notify()
}

func (s *AppStore) requestHistoryLocked(chat *conversation, mode historyMode) {
	chat.stopHistory()
	if chat.history.opening() {
		mode = historyInitial
	}
	ctx, cancel := context.WithCancel(chat.ctx)
	req := &historyRequest{limit: historyPageSize, cancel: cancel}
	switch mode {
	case historyEarlier:
		req.before, req.epoch = chat.history.before, chat.history.epoch
	case historyRefresh:
		req.limit = max(historyPageSize, chat.history.limit)
	}
	chat.history.request, chat.history.failure, chat.history.mode = req, nil, mode
	chat.edits = make(map[string]rowEdit)
	go s.loadHistory(ctx, chat, chat.gateway, chat.session, req)
}

func readHistoryWindow(ctx context.Context, g *client.GatewayClient, session protocol.SessionSummary, req *historyRequest) (protocol.SessionDetail, error) {
	if session.Key == "" {
		resolved, err := g.PicoSession(ctx, session.ChatID)
		if err != nil || resolved.Key == "" {
			return protocol.SessionDetail{}, err
		}
		session = resolved
	}
	var before *int
	if req.before > 0 {
		before = &req.before
	}
	epoch := req.epoch
	var pages [][]protocol.Message
	var window protocol.SessionDetail
	for remaining := req.limit; remaining > 0; {
		limit := min(historyMaxPage, remaining)
		detail, err := g.GetSession(ctx, session.Key, limit, before)
		if err != nil {
			return protocol.SessionDetail{}, err
		}
		// A rewrite invalidates every position from the previous journal.
		// Restart at its newest page rather than splicing different versions.
		if epoch != "" && detail.HistoryEpoch != "" && epoch != detail.HistoryEpoch {
			return g.GetSession(ctx, session.Key, min(req.limit, historyMaxPage), nil)
		}
		epoch = detail.HistoryEpoch
		if before != nil && detail.NextBefore >= *before {
			return protocol.SessionDetail{}, errors.New("history cursor did not advance")
		}
		if len(pages) == 0 {
			window = detail
			window.Key = firstText(window.Key, session.Key)
			window.Title = firstText(window.Title, session.Title)
			window.Channel = firstText(window.Channel, session.Channel)
			window.Transport = firstText(window.Transport, session.Transport)
			window.ChatID = firstText(window.ChatID, session.ChatID)
		}
		pages = append(pages, detail.Messages)
		window.NextBefore = detail.NextBefore
		if window.NextBefore <= 0 {
			break
		}
		remaining -= limit
		before = new(detail.NextBefore)
	}
	if len(pages) > 1 {
		slices.Reverse(pages)
		window.Messages = slices.Concat(pages...)
	}
	return window, nil
}

func (s *AppStore) loadHistory(ctx context.Context, chat *conversation, node *gatewayState, session protocol.SessionSummary, req *historyRequest) {
	defer req.cancel()
	stop := context.AfterFunc(node.ctx, req.cancel)
	defer stop()
	detail, err := readHistoryWindow(ctx, node.client, session, req)
	history, turns := historyMessages(detail, session.ChatTransport())
	// Schema compilation and decoding must never block interactive snapshots.
	changes := make(map[string]surfaceChange)
	for _, m := range detail.Messages {
		if m.SurfaceID != "" && m.A2UI != nil {
			changes[m.SurfaceID] = projectSurface(m.SurfaceID, *m.A2UI)
		}
	}
	s.mu.Lock()
	if chat.history.request != req || chat.gateway != node || ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	active := s.chat == chat
	mode := chat.history.mode
	chat.history.request, chat.history.failure = nil, err
	if err == nil {
		chat.history.mode = historyIdle
		if detail.Key != "" && chat.session.Key == "" {
			chat.session.Key = detail.Key
			chat.session.Title = detail.Title
		}
		attach := chat.session.ChatID == "" && detail.ChatID != ""
		if attach {
			chat.session = detail.SessionSummary
			if chat.session.IsPico() {
				chat.session.ChatID = picoChatID(chat.session.ChatID)
			}
		}
		if mode == historyEarlier && req.epoch != "" && detail.HistoryEpoch != "" && req.epoch != detail.HistoryEpoch {
			mode = historyRefresh
		}
		chat.history.epoch = detail.HistoryEpoch
		chat.mergeHistory(history, turns, mode)
		for _, m := range detail.Messages {
			chat.cancelInputs(m.CancelledInputIDs)
			if !chat.surfaceManifest && m.SurfaceID != "" && m.A2UI != nil && chat.surfaces[m.SurfaceID] == nil && chat.edits[a2ui.MessageID(m.SurfaceID)] != rowRemoved {
				chat.commitSurface(changes[m.SurfaceID], m.TurnID, time.Time{})
			}
		}
		chat.history.before = detail.NextBefore
		if mode == historyEarlier {
			chat.history.limit += req.limit
		} else {
			chat.history.limit = req.limit
		}
		chat.showPendingApprovals()
		if attach {
			s.attachChatLocked(chat)
		}
	}
	chat.edits = nil
	s.mu.Unlock()
	if active {
		s.notify()
	}
}

// Only the server knows whether a command succeeded. Its request ID
// separates the old history from sends already queued behind the command.
func (chat *conversation) clearHistory(requestID string) {
	chat.stopHistory()
	cut := chat.index(requestID)
	previous := chat.messages
	chat.messageTimeline = messageTimeline{localSeq: chat.localSeq}
	for i, row := range previous {
		if cut >= 0 && i >= cut || cut < 0 && row.delivery == deliveryPending {
			chat.insert(row)
		}
	}
	chat.history = historyWindow{}
	chat.surfaces = make(surfaceIndex)
	chat.stageID = ""
	chat.cardRequests = nil
	chat.pauseTurn()
	chat.turnID, chat.turns = "", nil
	chat.activity = nil
	chat.usage = ContextUsage{}
	chat.compactionID = ""
}
