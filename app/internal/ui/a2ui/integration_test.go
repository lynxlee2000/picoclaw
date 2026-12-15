package a2ui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/gorilla/websocket"
	"github.com/sipeed/picoclaw/app/internal/store"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestEndToEndStoreToMyGoRendererRoundTrip(t *testing.T) {
	sentFrames := make(chan protocol.PicoFrame, 4)
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/info", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "remote"})
	})
	mux.HandleFunc("/v1/sessions", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("[]")) })
	mux.HandleFunc("/v1/feed", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("[]")) })
	mux.HandleFunc("/v1/approvals", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("[]")) })
	mux.HandleFunc("/v1/events", func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		_ = ws.WriteJSON(protocol.EventFrame{Type: "hello", Epoch: "initial"})
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	})
	mux.HandleFunc("/pico/ws", func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			var frame protocol.PicoFrame
			if ws.ReadJSON(&frame) != nil {
				return
			}
			sentFrames <- frame
			_ = ws.WriteJSON(protocol.PicoFrame{Type: "message.ack", Payload: map[string]any{"client_msg_id": frame.ID}})
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	appStore := store.NewAppStore(context.Background(), nil, nil)
	defer appStore.Close()
	if res := <-appStore.ConnectRemote(srv.URL, "tok"); res.Err != nil {
		t.Fatalf("ConnectRemote: %v", res.Err)
	}
	if err := appStore.NewChat("remote"); err != nil {
		t.Fatalf("NewChat: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if appStore.Snapshot().ChatConnected {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	st := NewState()
	tt := ui.NewTester(func(c *ui.Context) {
		snap := appStore.Snapshot()
		ui.Column(c).FillWidth().Padding(c.Theme().Space(2)).Gap(c.Theme().Space(2)).Children(func() {
			for _, m := range snap.Messages {
				if m.Kind == "a2ui" && m.A2UISurface != nil {
					View(c, st, Options{
						OnAction: func(msg proto.ClientMessage) {
							if _, err := appStore.SendA2UIAction(msg); err != nil {
								c.Toast("Send failed")
							}
						},
					})
				}
			}
		})
	}, 600, 500)

	// Stream an A2UI 1.0 card into AppStore.
	appStore.ApplyPicoFrame(protocol.PicoFrame{
		Type: "message.create",
		ID:   "ui-1",
		Payload: map[string]any{
			"kind":                 "a2ui",
			protocol.PicoA2UIEpoch: "live", protocol.PicoA2UISequence: 1,
			"content": "[Interactive UI: deploy-card]",
			"a2ui": []map[string]any{
				{"version": "1.0", "createSurface": map[string]any{"surfaceId": "deploy-card", "instanceId": "deploy-1", "catalogId": proto.BasicCatalogID}},
				{"version": "1.0", "updateComponents": map[string]any{
					"surfaceId": "deploy-card",
					"components": []map[string]any{
						{"id": "root", "component": "Card", "child": "col"},
						{"id": "col", "component": "Column", "children": []string{"title", "env", "btn"}},
						{"id": "title", "component": "Text", "text": map[string]any{"@path": "/heading"}, "variant": "h3"},
						{"id": "env", "component": "TextField", "label": "Target Environment", "value": map[string]any{"@path": "/env"}},
						{
							"id": "btn", "component": "Button", "child": "btn_lbl", "variant": "primary",
							"action": map[string]any{
								"event": map[string]any{
									"name":    "confirm_deploy",
									"context": map[string]any{"env": map[string]any{"@path": "/env"}},
								},
							},
						},
						{"id": "btn_lbl", "component": "Text", "text": "Deploy Now"},
					},
				}},
				{"version": "1.0", "updateDataModel": map[string]any{
					"surfaceId": "deploy-card",
					"path":      "/",
					"value":     map[string]any{"heading": "Release Approval", "env": ""},
				}},
			},
		},
	})
	st.Update(appStore.Snapshot().Messages[0].A2UISurface)
	tt.Frame()

	if !tt.HasText("Release Approval") || !tt.HasText("Target Environment") || !tt.HasText("Deploy Now") {
		t.Fatalf("expected rendered card, texts=%q", tt.Texts())
	}

	if err := tt.Click("Target Environment"); err != nil {
		t.Fatalf("Click Target Environment: %v", err)
	}
	tt.Type("staging")
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Deploy Now"); err != nil {
		t.Fatalf("Click Deploy Now: %v", err)
	}
	tt.Frame()

	select {
	case frame := <-sentFrames:
		if frame.Type != "a2ui.action" {
			t.Fatalf("sent type = %q, want a2ui.action", frame.Type)
		}
		raw, _ := json.Marshal(frame.Payload["a2ui"])
		if !strings.Contains(string(raw), `"name":"confirm_deploy"`) || !strings.Contains(string(raw), `"env":"staging"`) {
			t.Fatalf("unexpected a2ui action payload: %s", string(raw))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a2ui.action WebSocket frame")
	}

	// Server pushes updateDataModel -> card updates in place.
	appStore.ApplyPicoFrame(protocol.PicoFrame{
		Type: "message.create",
		ID:   "ui-2",
		Payload: map[string]any{
			"kind":                 "a2ui",
			protocol.PicoA2UIEpoch: "live", protocol.PicoA2UISequence: 2,
			"a2ui": []map[string]any{
				{"version": "1.0", "updateDataModel": map[string]any{
					"surfaceId": "deploy-card",
					"path":      "/heading",
					"value":     "Deployed to staging",
				}},
			},
		},
	})
	st.Update(appStore.Snapshot().Messages[0].A2UISurface)
	tt.Frame()
	if !tt.HasText("Deployed to staging") || tt.HasText("Release Approval") {
		t.Fatalf("expected in-place update, texts=%q", tt.Texts())
	}
	if tt.FramePending() {
		t.Fatal("expected view to settle with no pending frames")
	}
}
