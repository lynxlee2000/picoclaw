package store

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type conversation struct {
	gateway *gatewayState
	session protocol.SessionSummary
	ctx     context.Context
	cancel  context.CancelFunc
	stream  *client.ChatStream
	messageTimeline
	cardMu       sync.Mutex // Serializes card projections without blocking UI snapshots.
	cards        a2ui.Snapshot
	cardError    error
	cardRequests map[string]cardRequest
	activeCards  cardIndex
	turnCardSeq  uint64
	activity     []ActivityStep
	usage        ContextUsage
	typing       bool
	typingSince  time.Time
	turn         uint64
	compactionID string
	connected    bool
	err          error
	history      historyWindow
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
		}
	}
	if activeID != "" && !seen[activeID] {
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
	} else {
		s.closeChatLocked()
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
	chat.stream = node.client.Chat(chat.ctx, chat.session.ChatID, func(frame protocol.PicoEvent) {
		s.receivePicoFrame(chat, node, frame)
	}, func(err error) {
		s.mu.Lock()
		active := s.chat == chat && chat.gateway == node && chat.ctx.Err() == nil
		if chat.gateway == node && chat.ctx.Err() == nil {
			chat.connected, chat.err = err == nil, err
			if err != nil {
				chat.typing = false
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
	return len(chat.cardRequests) > 0 || slices.ContainsFunc(chat.messages, func(m *ChatMessage) bool {
		return m.delivery == deliveryPending
	})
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
	return s.sendChatRequest(s.activeConversation(), req)
}

// SendChatRequestAsync starts encoding and queuing a message for the
// conversation active at the time of the call.
func (s *AppStore) SendChatRequestAsync(req client.ChatRequest) <-chan Result[string] {
	chat := s.activeConversation()
	return asynchronously(func() (string, error) { return s.sendChatRequest(chat, req) })
}

func (s *AppStore) activeConversation() *conversation {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.chat
}

func (s *AppStore) sendChatRequest(chat *conversation, req client.ChatRequest) (string, error) {
	if strings.TrimSpace(req.Content) == "" && len(req.Attachments) == 0 {
		return "", errors.New("message is empty")
	}
	message, err := client.PrepareChatRequest(req)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	if chat == nil || s.chat != chat || chat.stream == nil || chat.history.opening() {
		s.mu.Unlock()
		return "", errors.New("conversation is unavailable for sending")
	}
	id, err := chat.stream.SendPrepared(message)
	if err == nil {
		chat.addMessage(ChatMessage{
			ID: id, Kind: "user", Text: req.Content, Media: slices.Clone(req.Attachments), delivery: deliveryPending,
			Queued: true, CreatedAt: time.Now(),
		})
	}
	s.mu.Unlock()
	if err == nil {
		s.notify()
	}
	return id, err
}

func (s *AppStore) SendA2UIAction(msg a2ui.ClientMessage) (string, error) {
	if msg.Action == nil || strings.TrimSpace(msg.Action.Name) == "" {
		return "", errors.New("a2ui action is empty")
	}
	request, err := client.PrepareA2UIAction(msg)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	chat := s.chat
	if chat == nil || chat.stream == nil || chat.history.opening() {
		s.mu.Unlock()
		return "", errors.New("conversation is unavailable for sending")
	}
	if err := chat.cards.CheckEvent(msg); err != nil {
		s.mu.Unlock()
		return "", err
	}
	instance := msg.Action.InstanceID
	if previous, ok := chat.cardRequests[instance]; ok {
		s.mu.Unlock()
		return previous.id, nil
	}
	chat.cardError = nil
	id, err := chat.stream.SendPrepared(request)
	if err == nil {
		if chat.cardRequests == nil {
			chat.cardRequests = make(map[string]cardRequest)
		}
		chat.cardRequests[instance] = cardRequest{id: id}
	}
	s.mu.Unlock()
	if err == nil {
		s.notify()
	}
	return id, err
}

func (s *AppStore) StopActiveSession() <-chan Result[struct{}] {
	s.mu.Lock()
	chat := s.chat
	if chat == nil || chat.gateway == nil {
		s.mu.Unlock()
		return action(func() error { return errGatewayDisconnected })
	}
	session, node, turn := chat.session, chat.gateway, chat.turn
	s.mu.Unlock()
	return action(func() error {
		s.mu.Lock()
		// A Gateway may have accepted a turn without sending a typing
		// indicator. Its identity, not the indicator, scopes cancellation.
		current := s.chat == chat && chat.gateway == node && chat.turn == turn
		s.mu.Unlock()
		if !current {
			return nil
		}
		var err error
		if session.Key != "" {
			err = node.client.StopSession(chat.ctx, session.Key)
		} else {
			// Route an unsaved chat before its first history key arrives.
			err = node.client.StopChat(chat.ctx, session.ChatID)
		}
		if err != nil {
			return err
		}
		s.mu.Lock()
		if s.chat == chat && chat.gateway == node && chat.turn == turn && chat.typing {
			chat.finishTurn(true)
		}
		s.mu.Unlock()
		s.notify()
		return nil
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
