package store

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/landiscovery"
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
// to the UI thread. Prefer SetDispatch and SetNotify when wiring callbacks
// concurrently with background work.
type AppStore struct {
	appReply    func(string, json.RawMessage)
	appReplyCh  chan appReplyItem
	Thumbnails  *ThumbnailCache
	Dispatch    func(func())
	Notify      func(Change)
	DiscoverLAN func(context.Context, time.Duration) ([]landiscovery.DiscoveredGateway, error)

	cbMu           sync.RWMutex
	ctx            context.Context
	cancel         context.CancelFunc
	registry       *Registry
	host           LocalConnector
	pool           client.MultiGatewayPool
	gatewayMu      sync.Mutex
	reconcileMu    sync.Mutex
	reconciling    bool
	lastReconcile  time.Time
	monitorStarted bool

	mu              sync.Mutex
	nodes           []*gatewayState
	activeID        string
	connectionSeq   uint64
	localConnecting bool
	chat            *conversation
	details         []*detailState
	retired         []RetiredConversation
}

// SetDispatch safely installs or clears the UI-thread dispatcher.
func (s *AppStore) SetDispatch(fn func(func())) {
	s.cbMu.Lock()
	s.Dispatch = fn
	s.cbMu.Unlock()
}

// SetNotify safely installs or clears the store change callback.
func (s *AppStore) SetNotify(fn func(Change)) {
	s.cbMu.Lock()
	s.Notify = fn
	s.cbMu.Unlock()
}

// Dispatcher returns the currently installed UI-thread dispatcher safely.
func (s *AppStore) Dispatcher() func(func()) {
	return s.dispatchFn()
}

func (s *AppStore) dispatchFn() func(func()) {
	s.cbMu.RLock()
	fn := s.Dispatch
	s.cbMu.RUnlock()
	return fn
}

func (s *AppStore) notifyFn() func(Change) {
	s.cbMu.RLock()
	fn := s.Notify
	s.cbMu.RUnlock()
	return fn
}

type gatewayState struct {
	GatewayNode
	client          *client.GatewayClient
	connection      GatewayRef
	sending         map[string]*conversation // Inactive chats with outstanding requests.
	retries         map[string]retryDrafts   // Local inputs only, no retained socket or timeline.
	ctx             context.Context
	cancel          context.CancelFunc
	refreshing      bool
	nextRefresh     refreshMode
	sessionRevision uint64
	needsModelRev   uint64
	seenHello       bool
	lastHello       *protocol.EventFrame
	approvalChanges map[string]approvalChange
	resolved        map[string]string
	resolvedTokens  []string
}

type approvalChange struct {
	approval protocol.Approval
	status   string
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
	Gateways         []GatewayNode
	ActiveGatewayID  string
	ActiveConnection GatewayRef
	SettingsEpoch    uint64
	ActiveSession    protocol.SessionSummary
	// Rows are immutable snapshots. Callers may filter their own pointer slice.
	Messages               []*ChatMessage
	Turns                  map[string]Turn
	CurrentTurnID          string
	Activity               []ActivityStep
	Usage                  ContextUsage
	Typing, ChatLoading    bool
	WaitingForReply        bool
	WorkingSince           time.Time // Local clock equivalent of the Gateway's typing start.
	Refreshing             bool
	ChatConnected, CanSend bool
	ChatError              error
	CardError              error
	surfaces               surfaceIndex
	HistoryFailed          bool
	HistoryBusy            bool
	HistoryBefore          int
	Details                []DetailRoute
	Approvals              []GatewayApproval
	FeedGroups             []FeedGroup
}

func (snapshot Snapshot) SurfaceRetired(id string) bool {
	return snapshot.surfaces != nil && snapshot.surfaces[id] == nil
}

func NewAppStore(ctx context.Context, registry *Registry, local LocalConnector) *AppStore {
	ctx, cancel := context.WithCancel(ctx)
	return &AppStore{ctx: ctx, cancel: cancel, registry: registry, host: local}
}

// Change is dispatched to the window after a store transaction. Retirement
// is explicit: absence from a paginated list does not imply deletion.
type Change struct{ Retired []RetiredConversation }
type RetiredConversation struct{ Gateway, SessionKey, ChatID string }

// A disconnect retires the whole gateway. A chat address is only a fallback
// until the conversation learns its storage key.
func (r RetiredConversation) Matches(gateway, key, chatID string) bool {
	if gateway != r.Gateway {
		return false
	}
	if r.SessionKey == "" {
		return true
	}
	if key != "" {
		return key == r.SessionKey
	}
	return r.ChatID != "" && chatID == r.ChatID
}

// GatewaySummary is a lightweight projection of one installed Gateway for views
// like Devices and Onboarding that do not need sessions, feed, approvals, or
// chat timeline clones.
type GatewaySummary struct {
	ID              string
	GatewayID       string
	Name            string
	Kind            string // "local" or "remote"
	Endpoint        string
	Connected       bool
	NeedsModel      bool
	HostName        string
	Platform        string
	Version         string
	Routes          []protocol.EndpointRoute
	ActiveRoute     protocol.RouteKind
	ActiveGatewayID string
	Active          bool
	Connection      GatewayRef
}

// GatewaysSummary returns lightweight summaries of all installed Gateways
// without cloning sessions, feed entries, approvals, or chat timeline data.
func (s *AppStore) GatewaysSummary() []GatewaySummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.nodes) == 0 {
		return nil
	}
	out := make([]GatewaySummary, 0, len(s.nodes))
	for _, entry := range s.nodes {
		kind := "remote"
		if entry.ID == "local" {
			kind = "local"
		}
		routes := protocol.NormalizeRoutes(append(entry.SavedGateway.AllRoutes(), entry.Info.Routes...))
		out = append(out, GatewaySummary{
			ID:              entry.ID,
			GatewayID:       entry.Info.GatewayID,
			Name:            entry.Name,
			Kind:            kind,
			Endpoint:        entry.Endpoint,
			Connected:       entry.Connected,
			NeedsModel:      entry.Info.NeedsModel,
			HostName:        entry.Info.HostName,
			Platform:        entry.Info.Platform,
			Version:         entry.Info.Version,
			Routes:          routes,
			ActiveRoute:     routeKindForURL(entry.Endpoint, routes),
			ActiveGatewayID: s.activeID,
			Active:          entry.ID == s.activeID,
			Connection:      entry.connection,
		})
	}
	return out
}

func (s *AppStore) notify() {
	s.mu.Lock()
	change := Change{Retired: s.retired}
	s.retired = nil
	s.mu.Unlock()
	notify := s.notifyFn()
	if notify == nil || s.ctx.Err() != nil {
		return
	}
	publish := func() {
		if s.ctx.Err() == nil {
			notify(change)
		}
	}
	if dispatch := s.dispatchFn(); dispatch != nil {
		dispatch(publish)
	} else {
		publish()
	}
}

func (s *AppStore) Snapshot() Snapshot {
	s.mu.Lock()
	out := Snapshot{ActiveGatewayID: s.activeID}
	var feed []FeedEntry
	for _, entry := range s.nodes {
		node := entry.GatewayNode
		if node.ID == s.activeID {
			out.ActiveConnection = entry.connection
			out.SettingsEpoch = entry.SettingsEpoch
		}
		out.Refreshing = out.Refreshing || entry.refreshing
		node.SavedGateway.Routes = slices.Clone(node.SavedGateway.Routes)
		node.Info.Capabilities = slices.Clone(node.Info.Capabilities)
		node.Info.Routes = slices.Clone(node.Info.Routes)
		node.Sessions = slices.Clone(node.Sessions)
		node.Approvals = slices.Clone(node.Approvals)
		node.Feed = slices.Clone(node.Feed)
		out.Gateways = append(out.Gateways, node)
		feed = append(feed, node.Feed...)
		for _, approval := range node.Approvals {
			out.Approvals = append(out.Approvals, GatewayApproval{node.ID, node.Name, approval})
		}
	}
	for _, route := range s.details {
		out.Details = append(out.Details, cloneDetail(route.DetailRoute))
	}
	if chat := s.chat; chat != nil {
		out.ActiveSession, out.Usage, out.Typing = chat.session, chat.usage, chat.running()
		out.Turns, out.CurrentTurnID = maps.Clone(chat.turns), chat.turnID
		if out.Typing {
			out.WorkingSince = chat.workingSince
		}
		out.WaitingForReply = out.Typing && chat.turnSurfaceChanges == chat.surfaceChanges && !chat.hasTurnOutput()
		out.CardError = chat.cardError
		out.surfaces = chat.surfaces
		out.ChatError = errors.Join(chat.err, chat.history.failure)
		out.HistoryFailed = chat.history.failure != nil
		out.HistoryBusy = chat.history.request != nil
		out.HistoryBefore = chat.history.before
		out.ChatConnected, out.ChatLoading = chat.connected, chat.history.opening()
		out.CanSend = chat.stream != nil && !chat.history.opening()
		out.Activity = slices.Clone(chat.activity)
		out.Messages = chat.timeline()
	}
	s.mu.Unlock()
	slices.SortStableFunc(out.Approvals, func(a, b GatewayApproval) int {
		return a.ExpiresAt.Compare(b.ExpiresAt)
	})
	out.FeedGroups = GroupFeed(time.Now(), feed)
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
	m.Sources = slices.Clone(m.Sources)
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
