package store

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

const feedLimit = 200

type LocalConnector interface {
	LocalAvailable() bool
	ConnectLocal(context.Context, string) (*client.GatewayClient, error)
}

type Result[T any] struct {
	Value T
	Err   error
}

// Actions complete on buffered result channels. Dispatch marshals notifications
// to the UI thread. Set Dispatch and Notify before starting the store.
type AppStore struct {
	Dispatch func(func())
	Notify   func()

	ctx       context.Context
	cancel    context.CancelFunc
	registry  *Registry
	host      LocalConnector
	pool      client.MultiGatewayPool
	gatewayMu sync.Mutex

	mu       sync.Mutex
	nodes    []*gatewayState
	activeID string
	chat     *conversation
	details  []*detailState
}

type gatewayState struct {
	GatewayNode
	client          *client.GatewayClient
	ctx             context.Context
	cancel          context.CancelFunc
	refreshing      bool
	nextRefresh     refreshMode
	sessionRevision uint64
	lastHello       *protocol.EventFrame
	approvalChanges map[string]approvalChange
	resolved        map[string]string
	resolvedTokens  []string
}

type approvalChange struct {
	approval protocol.Approval
	status   string
}

type conversation struct {
	gateway      *gatewayState
	session      protocol.SessionSummary
	ctx          context.Context
	cancel       context.CancelFunc
	stream       *client.ChatStream
	history      []ChatMessage
	messages     []ChatMessage
	activity     []ActivityStep
	usage        ContextUsage
	typing       bool
	turnStart    int
	turn         uint64
	compactionID string
	loading      bool
	connected    bool
	err          error
	historyErr   error
}

type detailState struct {
	DetailRoute
	cancel context.CancelFunc
}

type GatewayApproval struct {
	GatewayID, GatewayName string
	protocol.Approval
}

type Snapshot struct {
	Gateways               []GatewayNode
	ActiveGatewayID        string
	ActiveSession          protocol.SessionSummary
	Messages               []ChatMessage
	Activity               []ActivityStep
	Usage                  ContextUsage
	Typing, ChatLoading    bool
	Refreshing             bool
	ChatConnected, CanSend bool
	ChatError              error
	Details                []DetailRoute
	Approvals              []GatewayApproval
	FeedGroups             []FeedGroup
}

func NewAppStore(ctx context.Context, registry *Registry, local LocalConnector) *AppStore {
	ctx, cancel := context.WithCancel(ctx)
	return &AppStore{ctx: ctx, cancel: cancel, registry: registry, host: local}
}

func (s *AppStore) notify() {
	if s.Notify == nil || s.ctx.Err() != nil {
		return
	}
	if s.Dispatch != nil {
		s.Dispatch(s.Notify)
	} else {
		s.Notify()
	}
}

func (s *AppStore) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Snapshot{ActiveGatewayID: s.activeID}
	var feed []FeedEntry
	for _, entry := range s.nodes {
		node := entry.GatewayNode
		out.Refreshing = out.Refreshing || entry.refreshing
		node.Info.Capabilities = slices.Clone(node.Info.Capabilities)
		node.Sessions = slices.Clone(node.Sessions)
		node.Approvals = slices.Clone(node.Approvals)
		node.Feed = slices.Clone(node.Feed)
		out.Gateways = append(out.Gateways, node)
		feed = append(feed, node.Feed...)
		for _, approval := range node.Approvals {
			out.Approvals = append(out.Approvals, GatewayApproval{node.ID, node.Name, approval})
		}
	}
	slices.SortStableFunc(out.Approvals, func(a, b GatewayApproval) int {
		return a.ExpiresAt.Compare(b.ExpiresAt)
	})
	out.FeedGroups = GroupFeed(time.Now(), feed)
	for _, route := range s.details {
		out.Details = append(out.Details, cloneDetail(route.DetailRoute))
	}
	if chat := s.chat; chat != nil {
		out.ActiveSession, out.Usage, out.Typing = chat.session, chat.usage, chat.typing
		out.ChatError = errors.Join(chat.err, chat.historyErr)
		out.ChatConnected, out.ChatLoading = chat.connected, chat.loading
		out.CanSend = chat.stream != nil && !chat.loading
		out.Activity = slices.Clone(chat.activity)
		for _, batch := range [][]ChatMessage{chat.history, chat.messages} {
			for _, message := range batch {
				out.Messages = append(out.Messages, cloneMessage(message))
			}
		}
	}
	return out
}

func clone[T any](ptr *T) *T {
	if ptr == nil {
		return nil
	}
	copy := *ptr
	return &copy
}

func cloneMessage(m ChatMessage) ChatMessage {
	m.Media = slices.Clone(m.Media)
	m.ToolCard = clone(m.ToolCard)
	m.FailoverInfo = clone(m.FailoverInfo)
	if m.FailoverInfo != nil {
		m.FailoverInfo.Failures = slices.Clone(m.FailoverInfo.Failures)
	}
	m.ApprovalCard = clone(m.ApprovalCard)
	m.ArtifactCard = clone(m.ArtifactCard)
	m.UsageMeta = clone(m.UsageMeta)
	return m
}

func cloneDetail(route DetailRoute) DetailRoute {
	route.File, route.Skill, route.Channel = clone(route.File), clone(route.Skill), clone(route.Channel)
	route.Cron = clone(route.Cron)
	if route.Cron != nil {
		job := route.Cron
		job.Schedule.AtMS, job.Schedule.EveryMS = clone(job.Schedule.AtMS), clone(job.Schedule.EveryMS)
		job.State.NextRunAtMS, job.State.LastRunAtMS = clone(job.State.NextRunAtMS), clone(job.State.LastRunAtMS)
		job.State.RunHistory = slices.Clone(job.State.RunHistory)
	}
	return route
}

func asynchronously[T any](work func() (T, error)) <-chan Result[T] {
	result := make(chan Result[T], 1)
	go func() {
		value, err := work()
		result <- Result[T]{Value: value, Err: err}
		close(result)
	}()
	return result
}

func action(work func() error) <-chan Result[struct{}] {
	return asynchronously(func() (struct{}, error) { return struct{}{}, work() })
}

func (s *AppStore) Restore() <-chan Result[struct{}] {
	return action(func() error {
		if s.registry == nil {
			return nil
		}
		items, err := s.registry.List()
		if err != nil {
			return err
		}
		var result error
		for _, saved := range items {
			if s.ctx.Err() != nil {
				return s.ctx.Err()
			}
			token, err := s.registry.Token(saved.ID)
			if errors.Is(err, ErrSecretNotFound) {
				err = nil
			}
			var c *client.GatewayClient
			switch {
			case err != nil:
			case saved.ID == "local" && !s.LocalAvailable():
				continue
			case saved.ID == "local":
				c, err = s.host.ConnectLocal(s.ctx, token)
			default:
				c, err = client.New(saved.Endpoint, token)
			}
			if err == nil {
				saved.Endpoint = c.URL()
				s.gatewayMu.Lock()
				err = s.installGateway(saved, c, protocol.GatewayInfo{})
				s.gatewayMu.Unlock()
				s.notify()
			}
			if err != nil {
				result = errors.Join(result, fmt.Errorf("restore %s: %w", saved.Name, err))
			}
		}
		return result
	})
}

func (s *AppStore) LocalAvailable() bool { return s.host != nil && s.host.LocalAvailable() }

func (s *AppStore) ConnectLocal(savedToken ...string) <-chan Result[SavedGateway] {
	return asynchronously(func() (SavedGateway, error) {
		if !s.LocalAvailable() {
			return SavedGateway{}, errors.ErrUnsupported
		}
		token := ""
		if len(savedToken) != 0 {
			token = savedToken[0]
		} else if s.registry != nil {
			var err error
			token, err = s.registry.Token("local")
			if err != nil && !errors.Is(err, ErrSecretNotFound) {
				return SavedGateway{}, err
			}
		}
		c, err := s.host.ConnectLocal(s.ctx, token)
		if err != nil {
			return SavedGateway{}, err
		}
		info, err := c.Info(s.ctx)
		if err != nil {
			return SavedGateway{}, err
		}
		saved := SavedGateway{ID: "local", Name: firstText(info.OwnerName, "Local Gateway"), Endpoint: c.URL()}
		return saved, s.saveGateway(saved, token, c, info)
	})
}

func (s *AppStore) ConnectRemote(endpoint, token string) <-chan Result[SavedGateway] {
	return asynchronously(func() (SavedGateway, error) {
		return s.connectRemote(endpoint, token, protocol.GatewayInfo{})
	})
}

func (s *AppStore) PairWithCode(endpoint string, request protocol.PairingRequest) <-chan Result[SavedGateway] {
	return asynchronously(func() (SavedGateway, error) {
		c, err := client.New(endpoint, "")
		if err != nil {
			return SavedGateway{}, err
		}
		pair, err := c.Pair(s.ctx, request)
		if err != nil {
			return SavedGateway{}, err
		}
		return s.connectRemote(endpoint, pair.Token, pair.GatewayInfo)
	})
}

func (s *AppStore) connectRemote(endpoint, token string, info protocol.GatewayInfo) (SavedGateway, error) {
	c, err := client.New(endpoint, token)
	if err != nil {
		return SavedGateway{}, err
	}
	if info.GatewayID == "" {
		info, err = c.Info(s.ctx)
		if err != nil {
			return SavedGateway{}, err
		}
	}
	if info.GatewayID == "" || info.GatewayID == "local" {
		return SavedGateway{}, errors.New("Gateway returned an invalid ID")
	}
	saved := SavedGateway{ID: info.GatewayID, Name: firstText(info.OwnerName, c.URL()), Endpoint: c.URL()}
	return saved, s.saveGateway(saved, token, c, info)
}

func (s *AppStore) saveGateway(saved SavedGateway, token string, c *client.GatewayClient, info protocol.GatewayInfo) error {
	s.gatewayMu.Lock()
	err := s.ctx.Err()
	if err == nil && s.registry != nil {
		err = s.registry.Save(saved, token)
	}
	if err == nil {
		err = s.installGateway(saved, c, info)
	}
	s.gatewayMu.Unlock()
	if err == nil {
		s.notify()
	}
	return err
}

func (s *AppStore) installGateway(saved SavedGateway, c *client.GatewayClient, info protocol.GatewayInfo) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(s.ctx)
	node := &gatewayState{GatewayNode: GatewayNode{SavedGateway: saved, Info: info}, client: c, ctx: ctx, cancel: cancel}
	index := s.nodeIndex(saved.ID)
	if index >= 0 {
		previous := s.nodes[index]
		node.Sessions, node.Feed, node.Approvals = previous.Sessions, previous.Feed, previous.Approvals
		previous.cancel()
		s.nodes[index] = node
		if s.chat != nil && s.chat.gateway == previous {
			s.chat.gateway = node
			s.attachChatLocked(s.chat)
			if s.chat.loading {
				go s.loadHistory(s.chat, node, s.chat.session.Key)
			}
		}
	} else {
		s.nodes = append(s.nodes, node)
	}
	if s.activeID == "" {
		s.activeID = saved.ID
	}
	stream := c.Events(ctx, func(frame protocol.EventFrame) {
		s.applyEventFrame(node, frame)
	}, func(err error) {
		s.mu.Lock()
		if node.ctx.Err() != nil {
			s.mu.Unlock()
			return
		}
		node.Connected, node.Error = err == nil, err
		s.mu.Unlock()
		s.notify()
	})
	s.pool.Upsert(saved.ID, &client.Entry{ID: saved.ID, Client: c, Events: stream})
	return nil
}

func (s *AppStore) DisconnectGateway(id string) <-chan Result[struct{}] {
	return action(func() error {
		s.gatewayMu.Lock()
		if s.registry != nil {
			if err := s.registry.Remove(id); err != nil {
				s.gatewayMu.Unlock()
				return err
			}
		}
		s.mu.Lock()
		if index := s.nodeIndex(id); index >= 0 {
			s.nodes[index].cancel()
			s.nodes = slices.Delete(s.nodes, index, index+1)
		}
		s.pool.Remove(id)
		if s.activeID == id {
			s.closeChatLocked()
			s.activeID = ""
			if len(s.nodes) != 0 {
				s.activeID = s.nodes[0].ID
			}
		}
		s.details = slices.DeleteFunc(s.details, func(route *detailState) bool {
			if route.GatewayID == id {
				route.cancel()
				return true
			}
			return false
		})
		s.mu.Unlock()
		s.gatewayMu.Unlock()
		s.notify()
		return nil
	})
}

func (s *AppStore) Close() {
	s.cancel()
	s.mu.Lock()
	s.closeChatLocked()
	s.pool.Close()
	s.mu.Unlock()
}

func (s *AppStore) ReconnectAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pool.ReconnectAll()
	if s.chat != nil && s.chat.stream != nil {
		s.chat.stream.Reconnect()
	}
}

func (s *AppStore) nodeIndex(id string) int {
	return slices.IndexFunc(s.nodes, func(n *gatewayState) bool { return n.ID == id })
}

func (s *AppStore) nodeLocked(id string) *gatewayState {
	if index := s.nodeIndex(id); index >= 0 {
		return s.nodes[index]
	}
	return nil
}

func (s *AppStore) GatewayClient(id string) *client.GatewayClient {
	if entry := s.pool.Get(id); entry != nil {
		return entry.Client
	}
	return nil
}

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
	switch frame.Type {
	case "hello":
		if node.Info.GatewayID == "" {
			node.Info.GatewayID = frame.GatewayID
		}
		node.lastHello = &frame
		s.queueRefreshLocked(node, refreshFull)
	case "resync_required":
		hello := node.lastHello
		node.lastHello = nil
		// A resync immediately after hello carries the same snapshot cursor.
		if hello == nil || hello.Epoch != frame.Epoch || hello.CurrentSeq != frame.CurrentSeq {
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

func (s *AppStore) applyControlEventLocked(node *gatewayState, event protocol.ControlEvent) bool {
	var scope eventScope
	_ = json.Unmarshal(event.Scope, &scope)
	active := s.chat != nil && s.chat.gateway == node &&
		(s.chat.session.Key != "" && s.chat.session.Key == scope.SessionKey ||
			s.chat.session.ChatID != "" && s.chat.session.ChatID == picoChatID(scope.ChatID))
	if active && s.chat.session.Key == "" && scope.SessionKey != "" {
		s.chat.session.Key = scope.SessionKey
	}
	switch event.Kind {
	case "agent.approval.requested":
		var approval protocol.Approval
		if json.Unmarshal(event.Payload, &approval) == nil && approval.Token != "" {
			approval.SessionKey = firstText(approval.SessionKey, scope.SessionKey)
			s.applyApprovalLocked(node, approval, active, event.Time)
		}
	case "agent.approval.resolved":
		var resolved struct{ Token, Status string }
		if json.Unmarshal(event.Payload, &resolved) == nil {
			s.resolveApprovalLocked(node, resolved.Token, resolved.Status)
		}
	case "agent.follow_up.queued", "agent.steering.injected":
		if active {
			var payload struct {
				MessageID string `json:"message_id"`
			}
			_ = json.Unmarshal(event.Payload, &payload)
			if i := findMessage(s.chat.messages, payload.MessageID); i >= 0 {
				s.chat.messages[i].Queued = event.Kind == "agent.follow_up.queued"
				s.chat.messages[i].Steered = event.Kind == "agent.steering.injected"
			}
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
	if isFeedEvent(event.Kind) {
		node.Feed = mergeFeed([]FeedEntry{FormatFeedEntry(node.SavedGateway, event)}, node.Feed)
		return true
	}
	return active || event.Kind == "agent.approval.resolved"
}

func isFeedEvent(kind string) bool {
	return strings.HasPrefix(kind, "control.") || strings.HasPrefix(kind, "cron.") ||
		strings.HasPrefix(kind, "heartbeat.") || strings.HasPrefix(kind, "agent.approval.") ||
		kind == "agent.subturn.end" || kind == "channel.message.outbound_sent" || kind == "bus.inbound.published"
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

func (s *AppStore) applyApprovalLocked(node *gatewayState, approval protocol.Approval, inline bool, created time.Time) {
	status := node.resolved[approval.Token]
	if status == "" {
		putApproval(&node.Approvals, approval)
		if node.approvalChanges != nil {
			node.approvalChanges[approval.Token] = approvalChange{approval: approval}
		}
	}
	if s.chat != nil && s.chat.gateway == node && (inline ||
		approval.SessionKey != "" && approval.SessionKey == s.chat.session.Key) {
		s.chat.applyApprovalCard(approval, status, "", "", created)
	}
}

func putApproval(items *[]protocol.Approval, approval protocol.Approval) {
	for i, item := range *items {
		if item.Token != approval.Token {
			continue
		}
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
}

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
	go s.refresh(node, mode, node.sessionRevision)
}

func (s *AppStore) refresh(node *gatewayState, mode refreshMode, sessionRevision uint64) {
	var sessions []protocol.SessionSummary
	var feed []protocol.ControlEvent
	var approvals []protocol.Approval
	var sessionErr, feedErr, approvalErr error
	var jobs sync.WaitGroup
	if mode == refreshFull {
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
	if mode == refreshFull {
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
	if err := errors.Join(sessionErr, feedErr, approvalErr); err != nil || node.Connected {
		node.Error = err
	}
	node.refreshing = false
	if next := node.nextRefresh; next != 0 {
		node.nextRefresh = 0
		s.queueRefreshLocked(node, next)
	}
	s.mu.Unlock()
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
	if s.chat == nil || s.chat.gateway != node || s.chat.session.ChatID == "" {
		return
	}
	for _, session := range node.Sessions {
		if picoChatID(session.ChatID) == s.chat.session.ChatID && session.Channel == "pico" {
			s.chat.session = session
			s.chat.session.ChatID = picoChatID(session.ChatID)
			return
		}
	}
}

var errGatewayDisconnected = errors.New("Gateway is disconnected")

func (s *AppStore) gateway(id string) (*gatewayState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	node := s.nodeLocked(id)
	if node == nil || node.ctx.Err() != nil {
		return nil, errGatewayDisconnected
	}
	return node, nil
}

func (s *AppStore) CreatePairingTicket(id string) <-chan Result[protocol.PairingTicket] {
	return asynchronously(func() (protocol.PairingTicket, error) {
		node, err := s.gateway(id)
		if err != nil {
			return protocol.PairingTicket{}, err
		}
		return node.client.CreatePairingTicket(node.ctx)
	})
}

func (s *AppStore) LoadDevices(id string) <-chan Result[[]protocol.Device] {
	return asynchronously(func() ([]protocol.Device, error) {
		node, err := s.gateway(id)
		if err != nil {
			return nil, err
		}
		return node.client.ListDevices(node.ctx)
	})
}

func (s *AppStore) RevokeDevice(id, deviceID string) <-chan Result[struct{}] {
	return action(func() error {
		node, err := s.gateway(id)
		if err != nil {
			return err
		}
		return node.client.RevokeDevice(node.ctx, deviceID)
	})
}

func (s *AppStore) ResolveApproval(id, token string, approve bool) <-chan Result[struct{}] {
	return action(func() error {
		node, err := s.gateway(id)
		if err != nil {
			return err
		}
		if err := node.client.ResolveApproval(node.ctx, token, approve); err != nil {
			return err
		}
		status := "denied"
		if approve {
			status = "approved"
		}
		s.mu.Lock()
		if node.ctx.Err() == nil {
			s.resolveApprovalLocked(node, token, status)
		}
		s.mu.Unlock()
		s.notify()
		return nil
	})
}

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
	s.closeChatLocked()
	ctx, cancel := context.WithCancel(s.ctx)
	if session.Channel == "pico" {
		session.ChatID = picoChatID(session.ChatID)
	}
	chat := &conversation{gateway: node, session: session, ctx: ctx, cancel: cancel, loading: session.Key != ""}
	s.activeID, s.chat = id, chat
	chat.showPendingApprovals()
	s.attachChatLocked(chat)
	if chat.loading {
		go s.loadHistory(chat, node, session.Key)
	}
	s.mu.Unlock()
	s.notify()
	return nil
}

func (s *AppStore) attachChatLocked(chat *conversation) {
	if chat.stream != nil {
		chat.stream.Close()
		chat.stream = nil
	}
	if chat.session.ChatID == "" || (chat.session.Channel != "" && chat.session.Channel != "pico") {
		return
	}
	node := chat.gateway
	chat.connected = false
	chat.stream = node.client.Chat(chat.ctx, chat.session.ChatID, func(frame protocol.PicoFrame) {
		s.mu.Lock()
		active := s.chat == chat && chat.gateway == node && chat.ctx.Err() == nil
		if active {
			s.applyPicoFrameLocked(chat, frame)
		}
		s.mu.Unlock()
		if active {
			s.notify()
		}
	}, func(err error) {
		s.mu.Lock()
		active := s.chat == chat && chat.gateway == node && chat.ctx.Err() == nil
		if active {
			chat.connected, chat.err = err == nil, err
		}
		s.mu.Unlock()
		if active {
			s.notify()
		}
	})
}

func (s *AppStore) loadHistory(chat *conversation, node *gatewayState, key string) {
	ctx, cancel := context.WithCancel(chat.ctx)
	defer cancel()
	stop := context.AfterFunc(node.ctx, cancel)
	defer stop()
	detail, err := node.client.GetSession(ctx, key, 100, nil)
	s.mu.Lock()
	if s.chat != chat || chat.gateway != node || ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	chat.historyErr, chat.loading = err, false
	if err == nil {
		if chat.session.ChatID == "" && detail.ChatID != "" {
			chat.session = detail.SessionSummary
			if chat.session.Channel == "pico" {
				chat.session.ChatID = picoChatID(chat.session.ChatID)
			}
			s.attachChatLocked(chat)
		}
		for _, item := range detail.Messages {
			switch item.Role {
			case "user", "assistant":
				if item.Content != "" {
					chat.history = append(chat.history, ChatMessage{Kind: item.Role, Text: item.Content, Done: true})
				}
			}
		}
	}
	s.mu.Unlock()
	s.notify()
}

func (s *AppStore) closeChatLocked() {
	if s.chat != nil {
		s.chat.cancel()
		if s.chat.stream != nil {
			s.chat.stream.Close()
		}
		s.chat = nil
	}
}

func (s *AppStore) SendMessage(text string, attachments ...protocol.Attachment) (string, error) {
	if strings.TrimSpace(text) == "" && len(attachments) == 0 {
		return "", errors.New("message is empty")
	}
	s.mu.Lock()
	chat := s.chat
	if chat == nil || chat.stream == nil || chat.loading {
		s.mu.Unlock()
		return "", errors.New("conversation is unavailable for sending")
	}
	id, err := chat.stream.Send(text, attachments...)
	if err == nil {
		chat.messages = append(chat.messages, ChatMessage{
			ID: id, Kind: "user", Text: text, Media: slices.Clone(attachments), Queued: true, CreatedAt: time.Now(),
		})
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
	var key string
	var node *gatewayState
	var turn uint64
	var typing bool
	if chat != nil {
		key, node, turn, typing = chat.session.Key, chat.gateway, chat.turn, chat.typing
	}
	s.mu.Unlock()
	return action(func() error {
		if key == "" {
			return errors.New("the active session has no Gateway key yet")
		}
		if err := node.client.StopSession(chat.ctx, key); err != nil {
			return err
		}
		s.mu.Lock()
		if s.chat == chat && chat.turn == turn && typing {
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
	node.Sessions = slices.DeleteFunc(node.Sessions, func(item protocol.SessionSummary) bool { return item.Key == key })
	if s.chat != nil && s.chat.gateway == node && s.chat.session.Key == key {
		s.closeChatLocked()
	}
}

func (s *AppStore) PushDetail(route DetailRoute) error {
	s.mu.Lock()
	if route.GatewayID == "" {
		route.GatewayID = s.activeID
	}
	node := s.nodeLocked(route.GatewayID)
	if node == nil || node.ctx.Err() != nil {
		s.mu.Unlock()
		return errGatewayDisconnected
	}
	route.Loading, route.Error = route.Kind != "", nil
	ctx, cancel := context.WithCancel(node.ctx)
	state := &detailState{DetailRoute: cloneDetail(route), cancel: cancel}
	s.details = append(s.details, state)
	s.mu.Unlock()
	s.notify()
	if route.Loading {
		go s.loadDetail(ctx, node.client, state, route)
	}
	return nil
}

func (s *AppStore) PopDetail() {
	s.mu.Lock()
	if last := len(s.details) - 1; last >= 0 {
		s.details[last].cancel()
		s.details[last] = nil
		s.details = s.details[:last]
	}
	s.mu.Unlock()
	s.notify()
}

func (s *AppStore) loadDetail(ctx context.Context, c *client.GatewayClient, state *detailState, route DetailRoute) {
	switch route.Kind {
	case "file":
		file, etag, err := c.GetWorkspaceFile(ctx, route.Target)
		route.File, route.ETag, route.Error = &file, etag, err
	case "attachment":
		data, err := c.Media(ctx, route.Target)
		route.Error = err
		if err == nil && utf8.Valid(data) && !slices.Contains(data, 0) {
			const previewLimit = 384 << 10
			text := data
			if len(text) > previewLimit {
				end := previewLimit
				for !utf8.RuneStart(text[end]) {
					end--
				}
				text = text[:end]
			}
			route.File = &protocol.WorkspaceFileContent{Path: route.Title, Content: string(text), Truncated: len(text) < len(data)}
		}
	case "skill":
		skill, err := c.GetSkill(ctx, route.Target)
		route.Skill, route.Error = &skill, err
	case "cron":
		jobs, err := c.ListCronJobs(ctx)
		route.Error = err
		if i := slices.IndexFunc(jobs, func(job client.CronJob) bool { return job.ID == route.Target }); i >= 0 {
			route.Cron = &jobs[i]
		} else if err == nil {
			route.Error = errors.New("cron job not found")
		}
	case "channel":
		channels, err := c.GetChannelsStatus(ctx)
		route.Error = err
		if channel, ok := channels[route.Target]; ok {
			route.Channel = &channel
		} else if err == nil && route.Channel == nil {
			route.Error = errors.New("channel not found")
		}
	default:
		route.Error = errors.New("unknown detail route")
	}
	route.Loading = false
	s.mu.Lock()
	active := ctx.Err() == nil
	if active {
		state.DetailRoute = route
	}
	s.mu.Unlock()
	if active {
		s.notify()
	}
}
