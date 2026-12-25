package controlapi

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/agent"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/wsutil"
)

const eventWindow = 2048

type eventBroker struct {
	mu        sync.Mutex
	id, epoch string
	seq       uint64
	ring      [][]byte
	clients   map[*wsutil.AsyncConn]eventFilter
	slots     chan struct{}
	closed    bool
	closeOnce sync.Once
	sub       events.Subscription
	feedMu    sync.Mutex
	feed      []protocol.ControlEvent
	feedPath  string
	feedQueue chan protocol.ControlEvent
	feedDone  chan struct{}
}

type eventFilter struct {
	includeDeltas bool
	kinds         []string
}

func (f eventFilter) matches(kind string, delta bool) bool {
	if len(f.kinds) == 0 {
		return !delta || f.includeDeltas
	}
	return slices.ContainsFunc(f.kinds, func(pattern string) bool {
		if pattern == "" {
			return false
		}
		if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
			if delta && prefix == "" && !f.includeDeltas {
				return false
			}
			return strings.HasPrefix(kind, prefix)
		}
		if strings.HasSuffix(pattern, ".") {
			return strings.HasPrefix(kind, pattern)
		}
		return kind == pattern
	})
}

func newEventBroker(
	ctx context.Context,
	id, home string,
	bus events.Bus,
	limits config.ControlPlaneConfig,
) (*eventBroker, error) {
	b := &eventBroker{
		id:        id,
		epoch:     rand.Text(),
		clients:   make(map[*wsutil.AsyncConn]eventFilter),
		slots:     make(chan struct{}, limits.MaxEventSubscribers),
		ring:      make([][]byte, limits.EventRingBufferSize),
		feedPath:  filepath.Join(home, "state", "feed-events.jsonl"),
		feedQueue: make(chan protocol.ControlEvent, 512),
		feedDone:  make(chan struct{}),
	}
	if err := os.MkdirAll(filepath.Dir(b.feedPath), 0o700); err != nil {
		return nil, err
	}
	for _, path := range b.recentFeedPaths(time.Now().UTC()) {
		if err := b.loadFeed(path); err != nil {
			logger.Warnf("Control feed history: %v", err)
		}
	}
	var err error
	b.sub, err = bus.Channel().Subscribe(ctx, events.SubscribeOptions{Name: "control-events", Buffer: 2048}, b.accept)
	if err != nil {
		return nil, err
	}
	go b.writeFeed()
	return b, nil
}

func (b *eventBroker) close() {
	b.closeOnce.Do(func() {
		_ = b.sub.Close()
		b.mu.Lock()
		b.closed = true
		for c := range b.clients {
			c.Close()
		}
		b.mu.Unlock()
		<-b.sub.Done()
		close(b.feedQueue)
		<-b.feedDone
	})
}

// Project the runtime payload before encoding it for either live delivery or
// replay. Turn bodies can include private form fields used by internal hooks.
func controlPayload(e events.Event) any {
	switch e.Kind {
	case events.KindAgentTurnStart:
		p, _ := e.Payload.(agent.TurnStartPayload)
		return struct{ MediaCount int }{p.MediaCount}
	case events.KindAgentTurnEnd:
		p, _ := e.Payload.(agent.TurnEndPayload)
		return struct {
			Status          agent.TurnEndStatus
			Iterations      int
			Duration        time.Duration
			FinalContentLen int
		}{p.Status, p.Iterations, p.Duration, p.FinalContentLen}
	case events.KindAgentSteeringInjected:
		p, _ := e.Payload.(agent.SteeringInjectedPayload)
		return protocol.SteeringInjected{
			TurnID: p.TurnID, InitialCount: p.InitialCount, MessageIDs: p.MessageIDs,
			Count: p.Count, TotalContentLen: p.TotalContentLen,
		}
	default:
		return e.Payload
	}
}

func (b *eventBroker) hasMatchingClient(kind string, delta bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, filter := range b.clients {
		if filter.matches(kind, delta) {
			return true
		}
	}
	return false
}

func (b *eventBroker) accept(_ context.Context, e events.Event) error {
	isDelta := e.Kind == events.KindAgentLLMDelta
	if isDelta && !b.hasMatchingClient(string(e.Kind), true) {
		return nil
	}
	e.Payload = controlPayload(e)
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	var event protocol.ControlEvent
	if err := json.Unmarshal(data, &event); err != nil {
		return err
	}
	if len(event.Payload) > 256<<10 {
		event.Payload = json.RawMessage(`{"truncated":true}`)
	}
	b.broadcast(event, isDelta)
	if protocol.IsFeedEvent(event.Kind) {
		b.feedMu.Lock()
		b.appendFeed(event)
		b.feedMu.Unlock()
		select {
		case b.feedQueue <- event:
		default: // Keep the live feed available when disk persistence falls behind.
		}
	}
	return nil
}

func (b *eventBroker) broadcast(event protocol.ControlEvent, delta bool) {
	if delta {
		encoded, err := json.Marshal(protocol.EventFrame{Type: "event", Event: &event})
		if err != nil {
			return
		}
		b.mu.Lock()
		for conn, filter := range b.clients {
			if filter.matches(event.Kind, true) {
				_ = conn.Send(encoded)
			}
		}
		b.mu.Unlock()
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	frame := protocol.EventFrame{Type: "event", Seq: b.seq + 1, Event: &event}
	encoded, err := json.Marshal(frame)
	if err != nil {
		return
	}
	if len(b.ring) > 0 {
		b.ring[b.seq%uint64(len(b.ring))] = encoded
	}
	b.seq++
	for conn, filter := range b.clients {
		if filter.matches(event.Kind, false) {
			_ = conn.Send(encoded)
		}
	}
}

func (b *eventBroker) bootstrap(last uint64, epoch string) [][]byte {
	oldest := uint64(0)
	if b.seq > 0 {
		oldest = b.seq - min(b.seq, uint64(len(b.ring))) + 1
	}
	frame := protocol.EventFrame{Type: "hello", GatewayID: b.id, Epoch: b.epoch, CurrentSeq: b.seq, OldestSeq: oldest}
	hello, _ := json.Marshal(frame)
	first := [][]byte{hello}
	if last > b.seq || (last > 0 && last+1 < oldest) || (epoch != "" && epoch != b.epoch) {
		frame.Type = "resync_required"
		resync, _ := json.Marshal(frame)
		return append(first, resync)
	}
	if last != 0 {
		for seq := last + 1; seq <= b.seq; seq++ {
			first = append(first, b.ring[(seq-1)%uint64(len(b.ring))])
		}
	}
	return first
}

func (s *server) serveEvents(w http.ResponseWriter, r *http.Request) {
	b := s.events
	var last uint64
	if raw := r.URL.Query().Get("last_seq"); raw != "" {
		var err error
		last, err = strconv.ParseUint(raw, 10, 64)
		if err != nil {
			problem(w, http.StatusBadRequest, "invalid_last_seq")
			return
		}
	}
	principal := principalFrom(r)
	select {
	case b.slots <- struct{}{}:
		defer func() { <-b.slots }()
	default:
		problem(w, http.StatusServiceUnavailable, "too_many_event_connections")
		return
	}
	responseHeaders := http.Header{}
	if principal.Subprotocol != "" {
		responseHeaders.Set("Sec-WebSocket-Protocol", principal.Subprotocol)
	}
	upgrader := websocket.Upgrader{HandshakeTimeout: 5 * time.Second, CheckOrigin: func(r *http.Request) bool {
		bearer := strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
		return s.originAllowed(r, s.requireAuth) || (s.requireAuth && bearer && len(r.Cookies()) == 0)
	}}
	raw, err := upgrader.Upgrade(w, r, responseHeaders)
	if err != nil {
		return
	}
	untrack, ok := s.devices.attach(principal.Device.ID, remoteIP(r), func() { _ = raw.Close() })
	if !ok {
		_ = raw.Close()
		return
	}
	defer untrack()
	raw.SetReadLimit(4096)
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		_ = raw.Close()
		return
	}
	ping := time.Duration(s.limits.WSPingInterval) * time.Second
	readTimeout := ping + time.Duration(s.limits.WSPongTimeout)*time.Second
	transport := wsutil.New(raw)
	transport.SetWriteTimeout(time.Duration(s.limits.WSWriteTimeout) * time.Second)
	conn := wsutil.NewAsync(
		transport,
		s.limits.EventSubscriberQueueSize,
		ping,
		readTimeout,
		b.bootstrap(last, r.URL.Query().Get("epoch"))...)
	b.clients[conn] = eventFilter{includeDeltas: r.URL.Query().Get("include_deltas") == "1"}
	b.mu.Unlock()
	defer func() {
		conn.Close()
		b.mu.Lock()
		delete(b.clients, conn)
		b.mu.Unlock()
	}()
	for {
		var frame protocol.EventFrame
		if err := raw.ReadJSON(&frame); err != nil {
			return
		}
		_ = raw.SetReadDeadline(time.Now().Add(readTimeout))
		switch frame.Type {
		case "ping":
			_ = conn.SendJSON(protocol.EventFrame{Type: "pong"})
		case "subscribe":
			b.mu.Lock()
			b.clients[conn] = eventFilter{kinds: frame.Kinds}
			b.mu.Unlock()
		}
	}
}

func (b *eventBroker) appendFeed(event protocol.ControlEvent) {
	if len(b.feed) < eventWindow {
		b.feed = append(b.feed, event)
		return
	}
	copy(b.feed, b.feed[1:])
	b.feed[len(b.feed)-1] = event
}

func (b *eventBroker) serveFeed(w http.ResponseWriter, r *http.Request) {
	limit, before := pageSize(r, 50, 200), r.URL.Query().Get("before")
	b.feedMu.Lock()
	end := len(b.feed)
	if before != "" {
		end = slices.IndexFunc(b.feed, func(e protocol.ControlEvent) bool { return e.ID == before })
		if end < 0 {
			end = 0
		}
	}
	items := append([]protocol.ControlEvent{}, b.feed[max(0, end-limit):end]...)
	b.feedMu.Unlock()
	slices.Reverse(items)
	respond(w, http.StatusOK, items)
}

const feedRetentionDays = 7

func (b *eventBroker) recentFeedPaths(now time.Time) []string {
	earliest := now.AddDate(0, 0, 1-feedRetentionDays).Format(time.DateOnly)
	candidates, err := filepath.Glob(b.feedPath + ".*")
	if err != nil {
		logger.Warnf("List control feed files: %v", err)
	}
	var dated []string
	for _, candidate := range candidates {
		day := strings.TrimPrefix(candidate, b.feedPath+".")
		if _, err := time.Parse(time.DateOnly, day); err != nil {
			continue
		}
		if day < earliest {
			if err := os.Remove(candidate); err != nil && !errors.Is(err, os.ErrNotExist) {
				logger.Warnf("Remove expired control feed: %v", err)
			}
		} else {
			dated = append(dated, candidate)
		}
	}
	var paths []string
	for _, legacy := range []string{b.feedPath + ".1", b.feedPath} {
		if info, err := os.Stat(legacy); err == nil {
			if info.ModTime().UTC().Format(time.DateOnly) >= earliest {
				paths = append(paths, legacy)
			} else if err := os.Remove(legacy); err != nil && !errors.Is(err, os.ErrNotExist) {
				logger.Warnf("Remove expired control feed: %v", err)
			}
		}
	}
	return append(paths, dated...)
}

func (b *eventBroker) writeFeed() {
	defer close(b.feedDone)
	var file *os.File
	defer func() {
		if file != nil {
			_ = file.Close()
		}
	}()
	var day string
	for event := range b.feedQueue {
		now := time.Now().UTC()
		today := now.Format(time.DateOnly)
		if today != day {
			if file != nil {
				_ = file.Close()
			}
			day = today
			b.recentFeedPaths(now)
			var err error
			file, err = os.OpenFile(b.feedPath+"."+day, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
			if err != nil {
				logger.Warnf("Open control feed: %v", err)
			}
		}
		if file == nil {
			continue
		}
		data, err := json.Marshal(event)
		if err == nil && len(data) <= 256<<10 {
			_, err = file.Write(append(data, '\n'))
		}
		if err != nil {
			logger.Warnf("Persist control feed: %v", err)
		}
	}
}

func (b *eventBroker) loadFeed(path string) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 257<<10)
	for scanner.Scan() {
		var e protocol.ControlEvent
		if json.Unmarshal(scanner.Bytes(), &e) == nil && e.ID != "" {
			b.appendFeed(e)
		}
	}
	return scanner.Err()
}
