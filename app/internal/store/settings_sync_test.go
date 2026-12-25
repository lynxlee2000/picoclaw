package store

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestSettingsResyncClearsPreviousAudio(t *testing.T) {
	// Keep a refresh marked in progress so this test covers the event state
	// transition without opening network connections.
	node := &gatewayState{ctx: t.Context(), refreshing: true}
	node.ID = "local"
	s := &AppStore{ctx: t.Context(), nodes: []*gatewayState{node}, activeID: node.ID}
	hello := protocol.EventFrame{Type: "hello", GatewayID: "test", Epoch: "stream", CurrentSeq: 1}
	s.applyEventFrame(node, hello)
	before := s.SettingsState()
	if before.Epoch != 0 {
		t.Fatal("initial hello forced another settings read")
	}
	push := func() {
		s.ApplyControlEvent(node.ID, protocol.ControlEvent{Kind: protocol.AudioModelEvent, Payload: []byte(`{"model":"test","status":"downloading","progress":0.4}`)})
		if s.SettingsState().Audio == nil {
			t.Fatal("lost audio event")
		}
	}
	push()
	hello.CurrentSeq++
	s.applyEventFrame(node, hello)
	reconnect := s.SettingsState()
	if reconnect.Audio != nil || reconnect.Epoch <= before.Epoch {
		t.Fatal("reconnect kept pre-disconnect data")
	}
	resync := hello
	resync.Type = "resync_required"
	s.applyEventFrame(node, resync)
	if s.SettingsState().Epoch != reconnect.Epoch {
		t.Fatal("duplicate resync caused two refreshes")
	}
	push()
	resync.CurrentSeq++
	s.applyEventFrame(node, resync)
	after := s.SettingsState()
	if after.Audio != nil || after.Epoch <= reconnect.Epoch {
		t.Fatal("standalone resync did not invalidate old data")
	}
}

func TestControlEventsAppendFeedAndRefreshPreservesNewerNeedsModel(t *testing.T) {
	infoStarted := make(chan struct{})
	releaseInfo := make(chan struct{})
	var failInfo atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/info":
			if failInfo.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			select {
			case <-infoStarted:
			default:
				close(infoStarted)
			}
			<-releaseInfo
			_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{
				GatewayID:  "gw-nm",
				NeedsModel: true,
			})
		case "/v1/sessions", "/v1/feed", "/v1/approvals":
			_, _ = w.Write([]byte("[]"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := client.New(srv.URL, "tok")
	if err != nil {
		t.Fatal(err)
	}
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	node := &gatewayState{
		GatewayNode: GatewayNode{
			SavedGateway: SavedGateway{ID: "gw-nm", Name: "GW", Endpoint: srv.URL},
			Info:         protocol.GatewayInfo{GatewayID: "gw-nm", NeedsModel: true},
			Connected:    true,
		},
		client: c,
		ctx:    s.ctx,
	}
	s.nodes = []*gatewayState{node}
	s.activeID = node.ID

	// Start full refresh while /v1/info blocks returning stale NeedsModel=true.
	s.RefreshAll()
	select {
	case <-infoStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("/v1/info did not start")
	}

	// While /v1/info is in flight, a newer control event sets NeedsModel=false
	// and must also be recorded in node.Feed.
	s.ApplyControlEvent(node.ID, protocol.ControlEvent{
		ID:      "ev-cfg",
		Kind:    "control.config.updated",
		Time:    time.Now(),
		Payload: json.RawMessage(`{"needs_model":false}`),
	})
	s.ApplyControlEvent(node.ID, protocol.ControlEvent{
		ID:   "ev-dev",
		Kind: "control.device.paired",
		Time: time.Now(),
	})

	close(releaseInfo)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		done := !node.refreshing
		s.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	snap := s.Snapshot()
	if snap.Gateways[0].Info.NeedsModel {
		t.Fatal("stale /v1/info overwrote NeedsModel=false from newer control event")
	}
	var seenCfg, seenDev bool
	for _, entry := range snap.Gateways[0].Feed {
		if entry.ID == "ev-cfg" {
			seenCfg = true
		}
		if entry.ID == "ev-dev" {
			seenDev = true
		}
	}
	if !seenCfg || !seenDev {
		t.Fatalf("control events skipped node.Feed: %+v", snap.Gateways[0].Feed)
	}

	// Verify /v1/info error is captured in node.Error.
	failInfo.Store(true)
	s.RefreshAll()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		done := !node.refreshing
		s.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if snap := s.Snapshot(); snap.Gateways[0].Error == nil {
		t.Fatal("expected /v1/info error to be included in node.Error")
	}
}
