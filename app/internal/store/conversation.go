package store

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"

	"time"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type conversation struct {
	gateway *gatewayState
	session protocol.SessionSummary
	ctx     context.Context
	cancel  context.CancelFunc
	stream  *client.ChatStream
	messageTimeline
	stageID                            string
	surfaces                           surfaceIndex
	surfaceManifest                    bool
	cardError                          error
	cardRequests                       map[string]string
	surfaceChanges, turnSurfaceChanges uint64
	activity                           []ActivityStep
	usage                              ContextUsage
	stop                               *pendingStop
	turnID                             string
	turns                              map[string]Turn
	workingSince                       time.Time
	compactionID                       string
	connected                          bool
	err                                error
	history                            historyWindow
}

// MainChatID is the stable Pico conversation on each Gateway. It uses normal
// Pico routing, separate from the agent's fallback for system events.
const MainChatID = "main"

// ActiveSession reads the current selection without copying the timeline.
func (s *AppStore) ActiveSession() (string, protocol.SessionSummary) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chat == nil {
		return s.activeID, protocol.SessionSummary{}
	}
	return s.activeID, s.chat.session
}

// ChatSessions returns only the conversations that can be opened in the
// active Gateway's Pico channel. The main chat has its own permanent entry.
func (s *AppStore) ChatSessions() (gatewayID, activeID string, recent []protocol.SessionSummary) {
	s.mu.Lock()
	defer s.mu.Unlock()
	node := s.nodeLocked(s.activeID)
	if node == nil {
		return "", "", nil
	}
	if s.chat != nil && s.chat.gateway == node && s.chat.session.IsPico() {
		activeID = s.chat.session.ChatID
	}
	seen := map[string]bool{"": true, MainChatID: true}
	for _, item := range node.Sessions {
		if !item.IsPico() || item.Key == "" {
			continue
		}
		item.ChatID = picoChatID(item.ChatID)
		if !seen[item.ChatID] {
			seen[item.ChatID] = true
			recent = append(recent, item)
		}
	}
	for id, chat := range node.sending {
		if !seen[id] {
			recent = append(recent, chat.session)
			seen[id] = true
		}
	}
	for id, retry := range node.retries {
		if !seen[id] {
			recent = append(recent, retry.session)
		}
	}
	if activeID != "" && !seen[activeID] && (s.chat.session.Key != "" || len(s.chat.messages) > 0) {
		recent = append([]protocol.SessionSummary{s.chat.session}, recent...)
	}
	return node.ID, activeID, recent
}

func (s *AppStore) OpenMainChat(id string) error {
	return s.selectSession(id, protocol.SessionSummary{ChatID: MainChatID, Channel: "pico"})
}

// NewChat is only for an explicit request to start a separate conversation.
func (s *AppStore) NewChat(id string) error {
	return s.selectSession(id, protocol.SessionSummary{ChatID: strings.ToLower(rand.Text()), Channel: "pico"})
}

func (s *AppStore) OpenSession(id string, session protocol.SessionSummary) error {
	return s.selectSession(id, session)
}

func picoChatID(id string) string { return strings.TrimPrefix(id, "pico:") }

func (s *AppStore) selectSession(id string, session protocol.SessionSummary) error {
	s.mu.Lock()
	node := s.nodeLocked(id)
	if node == nil || node.ctx.Err() != nil {
		s.mu.Unlock()
		return errGatewayDisconnected
	}
	if chat := s.chat; chat != nil && chat.hasPending() {
		if chat.gateway.sending == nil {
			chat.gateway.sending = make(map[string]*conversation)
		}
		chat.gateway.sending[chat.session.ChatID] = chat
		s.chat = nil
	} else if s.chat != nil {
		s.chat.park()
		s.chat = nil
	}
	if session.IsPico() {
		if session.Key == "" && node.Info.ChatChannel != "" {
			session.Channel, session.Transport = node.Info.ChatChannel, "pico"
		}
		session.ChatID = picoChatID(session.ChatID)
		if chat := node.sending[session.ChatID]; chat != nil {
			delete(node.sending, session.ChatID)
			if session.Key != "" {
				chat.session = session
			}
			s.activeID, s.chat = id, chat
			chat.showPendingApprovals()
			if chat.connected {
				s.requestHistoryLocked(chat, historyRefresh)
			}
			s.mu.Unlock()
			s.notify()
			return nil
		}
	}
	ctx, cancel := context.WithCancel(s.ctx)
	chat := &conversation{gateway: node, session: session, ctx: ctx, cancel: cancel}
	if retry, ok := node.retries[session.ChatID]; ok && session.IsPico() {
		for _, m := range retry.rows {
			chat.insert(m)
		}
		delete(node.retries, session.ChatID)
	}
	if session.Key != "" || session.IsPico() && session.ChatID == MainChatID {
		chat.history.mode = historyInitial
	}
	s.activeID, s.chat = id, chat
	chat.showPendingApprovals()
	s.attachChatLocked(chat)
	if chat.history.opening() && chat.stream == nil {
		s.requestHistoryLocked(chat, historyInitial)
	}
	s.mu.Unlock()
	s.notify()
	return nil
}

func (s *AppStore) attachChatLocked(chat *conversation) {
	var pending []client.PreparedChatRequest
	reconnecting := chat.stream != nil
	if chat.stream != nil {
		pending = chat.stream.Close()
		chat.stream = nil
	}
	if chat.session.ChatID == "" || (chat.session.Channel != "" && !chat.session.IsPico()) {
		return
	}
	node := chat.gateway
	chat.connected = false
	chat.stream = node.client.Chat(chat.ctx, chat.session.ChatID, func(frame protocol.StreamFrame) {
		s.receiveStreamFrame(chat, node, frame)
	}, func(err error) {
		s.mu.Lock()
		active := s.chat == chat && chat.gateway == node && chat.ctx.Err() == nil
		if chat.gateway == node && chat.ctx.Err() == nil {
			chat.connected, chat.err = err == nil, err
			if err != nil {
				chat.surfaceManifest = false
				chat.pauseTurn()
			}
		}
		if active {
			// Subscribe before the first snapshot. Even an unsuccessful dial
			// still permits HTTP history. A later subscription revalidates it.
			switch {
			case chat.history.opening() && chat.history.request == nil:
				s.requestHistoryLocked(chat, historyInitial)
			case err == nil && reconnecting:
				s.requestHistoryLocked(chat, historyRefresh)
			}
		}
		reconnecting = true
		s.mu.Unlock()
		if active {
			s.notify()
		}
	}, pending...)
}

func (chat *conversation) hasPending() bool {
	return chat.stop != nil || len(chat.cardRequests) > 0 || slices.ContainsFunc(chat.messages, func(m *ChatMessage) bool {
		return m.delivery == deliveryPending
	})
}

type retryDrafts struct {
	session protocol.SessionSummary
	rows    []*ChatMessage
}

// History contains the IDs of withdrawn inputs, never their bodies. Keep
// local copies until retry, including inputs still awaiting a disposition.
func (chat *conversation) park() {
	node, id := chat.gateway, chat.session.ChatID
	var rows []*ChatMessage
	for _, row := range chat.messages {
		if row.Cancelled() || row.Unconfirmed() || row.delivery == deliveryAccepted && !row.Steered && row.TurnID != chat.turnID {
			rows = append(rows, row)
		}
	}
	if len(rows) > 0 && node != nil && chat.ctx.Err() == nil {
		if node.retries == nil {
			node.retries = make(map[string]retryDrafts)
		}
		node.retries[id] = retryDrafts{session: chat.session, rows: rows}
	}
	chat.close()
}

// The owner may have changed while an HTTP action was in flight.
func (chat *conversation) releaseBackground() bool {
	node, id := chat.gateway, chat.session.ChatID
	if node == nil || node.sending[id] != chat || chat.hasPending() {
		return false
	}
	delete(node.sending, id)
	chat.park()
	return true
}

func (chat *conversation) close() {
	chat.cancel()
	if chat.stream != nil {
		chat.stream.Close()
	}
}

func (s *AppStore) closeChatLocked() {
	if s.chat != nil {
		s.chat.close()
		s.chat = nil
	}
}

func (s *AppStore) SendMessage(text string, attachments ...protocol.Attachment) (string, error) {
	return s.SendChatRequest(client.ChatRequest{Content: text, Attachments: attachments})
}

// SendChatRequest enqueues one message with its own delivery preference.
func (s *AppStore) SendChatRequest(req client.ChatRequest) (string, error) {
	return s.sendChatRequest(s.activeConversation(), req, "")
}

// SendChatRequestAsync starts encoding and queuing a message for the
// conversation active at the time of the call.
func (s *AppStore) SendChatRequestAsync(req client.ChatRequest) <-chan Result[string] {
	chat := s.activeConversation()
	return asynchronously(func() (string, error) { return s.sendChatRequest(chat, req, "") })
}

// ResendCancelled preserves the original text and attachments. A new request
// ID is essential because the Gateway may already have acknowledged the old ID.
func (s *AppStore) ResendCancelled(id string) <-chan Result[string] {
	chat := s.activeConversation()
	return asynchronously(func() (string, error) {
		s.mu.Lock()
		if chat == nil || s.chat != chat || chat.index(id) < 0 {
			s.mu.Unlock()
			return "", errors.New("cancelled message is unavailable")
		}
		row := chat.messages[chat.index(id)]
		s.mu.Unlock()
		return s.sendChatRequest(chat, client.ChatRequest{Content: row.Text, Attachments: row.Media, Stream: row.stream}, id)
	})
}

func (s *AppStore) activeConversation() *conversation {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.chat
}

func (s *AppStore) sendChatRequest(chat *conversation, req client.ChatRequest, retryID string) (string, error) {
	if strings.TrimSpace(req.Content) == "" && len(req.Attachments) == 0 {
		return "", errors.New("message is empty")
	}
	s.mu.Lock()
	if chat == nil || chat.stream == nil || s.chat != chat {
		s.mu.Unlock()
		return "", errors.New("conversation is unavailable for sending")
	}
	stream := chat.stream
	s.mu.Unlock()
	message, err := stream.PrepareChatRequest(req)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	if chat == nil || s.chat != chat || chat.stream == nil || chat.history.opening() {
		s.mu.Unlock()
		return "", errors.New("conversation is unavailable for sending")
	}
	if retryID != "" {
		if i := chat.index(retryID); i < 0 || !chat.messages[i].Cancelled() {
			s.mu.Unlock()
			return "", errors.New("message is no longer cancelled")
		}
	}
	id, err := chat.stream.Enqueue(message, chat.stop != nil)
	if err == nil {
		if retryID != "" {
			chat.removeMessage(retryID)
		}
		chat.addMessage(ChatMessage{
			ID: id, TurnID: id, Kind: "user", Text: req.Content, Media: slices.Clone(req.Attachments), delivery: deliveryPending,
			Queued: true, CreatedAt: time.Now(), stream: clone(req.Stream),
		})
	}
	s.mu.Unlock()
	if err == nil {
		s.notify()
	}
	return id, err
}

func (s *AppStore) SendAction(msg client.Action) (string, error) {
	if strings.TrimSpace(msg.Name) == "" {
		return "", errors.New("surface action is empty")
	}
	request, err := client.PrepareAction(msg)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	chat := s.chat
	if chat == nil || chat.stream == nil || chat.history.opening() || chat.stop != nil {
		s.mu.Unlock()
		return "", errors.New("conversation is unavailable for sending")
	}
	instance := msg.SurfaceID
	if current := chat.surfaces[instance]; current == nil || current.Revision != msg.Revision {
		s.mu.Unlock()
		return "", ErrStaleAction
	}
	if msg.MCP {
		// MCP App RPC calls carry independent JSON-RPC IDs and may run concurrently;
		// never collapse them onto single-flight card debounce.
		chat.cardError = nil
		id, err := chat.stream.Enqueue(request, false)
		s.mu.Unlock()
		if err == nil {
			s.notify()
		}
		return id, err
	}
	if previous, ok := chat.cardRequests[instance]; ok {
		s.mu.Unlock()
		return previous, nil
	}
	chat.cardError = nil
	id, err := chat.stream.Enqueue(request, false)
	if err == nil {
		if chat.cardRequests == nil {
			chat.cardRequests = make(map[string]string)
		}
		chat.cardRequests[instance] = id
	}
	s.mu.Unlock()
	if err == nil {
		s.notify()
	}
	return id, err
}

type pendingStop struct {
	done chan struct{}
	err  error
}

// StopTurn targets the clock the user saw. A stale click must not stop
// the next turn, even when it started before the UI processed the click.
func (s *AppStore) StopTurn(id string) <-chan Result[struct{}] {
	s.mu.Lock()
	chat := s.chat
	if chat == nil || chat.gateway == nil {
		s.mu.Unlock()
		return action(func() error { return errGatewayDisconnected })
	}
	if stop := chat.stop; stop != nil {
		s.mu.Unlock()
		return action(func() error {
			<-stop.done
			return stop.err
		})
	}
	if chat.turnID != id || !chat.running() {
		s.mu.Unlock()
		return action(func() error { return nil })
	}
	// Install the barrier before returning to the composer. The WebSocket
	// is independent of the HTTP connection and could otherwise win the race.
	stop := &pendingStop{done: make(chan struct{})}
	chat.stop = stop
	session, node := chat.session, chat.gateway
	start, since := chat.turns[id].StartedAt, chat.workingSince
	ctx, cancel := context.WithCancel(chat.ctx)
	detach := context.AfterFunc(node.ctx, cancel)
	s.mu.Unlock()
	return action(func() error {
		err := node.client.StopTurn(ctx, session, id)
		detach()
		cancel()
		confirmed := err == nil
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && apiErr.Code == protocol.ErrTurnChanged {
			err = nil // The target already ended. Release new sends without changing its outcome.
		}
		s.mu.Lock()
		// An old connection cannot authorize sends on a replacement, even
		// if a late HTTP response reports success. Keep them for explicit retry.
		if chat.gateway != node || node.ctx.Err() != nil || chat.ctx.Err() != nil {
			confirmed, err = false, errGatewayDisconnected
		}
		// The socket can disconnect or start another turn while HTTP is in flight.
		if _, retained := chat.turns[id]; confirmed && retained {
			chat.finishTurn(id, protocol.TurnStopped, start.Add(time.Since(since)), 0)
		}
		chat.stop = nil
		if chat.stream != nil {
			chat.cancelInputs(chat.stream.ReleaseHeld(err == nil))
		}
		chat.releaseBackground()
		stop.err = err
		close(stop.done)
		s.mu.Unlock()
		s.notify()
		return err
	})
}

func (s *AppStore) ForkSession(id, key string, atIndex *int, title string) <-chan Result[protocol.SessionSummary] {
	atIndex = clone(atIndex)
	return asynchronously(func() (protocol.SessionSummary, error) {
		node, err := s.gateway(id)
		if err != nil {
			return protocol.SessionSummary{}, err
		}
		session, err := node.client.ForkSession(node.ctx, key, atIndex, title)
		if err != nil {
			return protocol.SessionSummary{}, err
		}
		s.mu.Lock()
		if node.ctx.Err() == nil {
			node.Sessions = slices.DeleteFunc(node.Sessions, func(item protocol.SessionSummary) bool { return item.Key == session.Key })
			node.Sessions = append([]protocol.SessionSummary{session}, node.Sessions...)
			s.refreshSessionsLocked(node)
		}
		s.mu.Unlock()
		s.notify()
		return session, nil
	})
}

func (s *AppStore) DeleteSession(id, key string) <-chan Result[struct{}] {
	return action(func() error {
		if key == "" {
			return errors.New("session key is required")
		}
		node, err := s.gateway(id)
		if err != nil {
			return err
		}
		if err := node.client.DeleteSession(node.ctx, key); err != nil {
			var apiErr *client.APIError
			if !errors.As(err, &apiErr) || apiErr.Status != 404 {
				return err
			}
		}
		s.mu.Lock()
		if node.ctx.Err() == nil {
			s.removeSessionLocked(node, key)
			s.refreshSessionsLocked(node)
		}
		s.mu.Unlock()
		s.notify()
		return nil
	})
}

func (s *AppStore) removeSessionLocked(node *gatewayState, key string) {
	retired := RetiredConversation{Gateway: node.ID, SessionKey: key}
	previousCount := len(node.Sessions)
	node.Sessions = slices.DeleteFunc(node.Sessions, func(item protocol.SessionSummary) bool {
		if item.Key != key {
			return false
		}
		if item.IsPico() {
			retired.ChatID = picoChatID(item.ChatID)
		}
		return true
	})
	for id, retry := range node.retries {
		if retired.Matches(node.ID, retry.session.Key, id) {
			delete(node.retries, id)
		}
	}
	for id, chat := range node.sending {
		if retired.Matches(node.ID, chat.session.Key, id) {
			chat.close()
			delete(node.sending, id)
		}
	}
	if chat := s.chat; chat != nil && chat.gateway == node {
		if retired.Matches(node.ID, chat.session.Key, chat.session.ChatID) {
			if chat.session.IsPico() {
				retired.ChatID = chat.session.ChatID
			}
			s.closeChatLocked()
		} else if len(node.Sessions) == previousCount && chat.session.Key == "" && chat.history.request != nil {
			// Deletion raced the first lookup, before either the list or the
			// active chat knew the key. Resolve it again after the deletion.
			s.requestHistoryLocked(chat, chat.history.mode)
		}
	}
	s.retired = append(s.retired, retired)
}
