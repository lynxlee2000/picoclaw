package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/session"
	"github.com/sipeed/picoclaw/pkg/tools"
	integrationtools "github.com/sipeed/picoclaw/pkg/tools/integration"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

func TestSurfaceToolUsesNegotiatedSchemaWithoutChangingOtherClients(t *testing.T) {
	registry := tools.NewToolRegistry()
	registry.Register(integrationtools.NewA2UITool(nil))
	registry.Register(integrationtools.CatalogTool{})
	ts := turnState{agent: &AgentInstance{Tools: registry}}
	for _, full := range []bool{true, false, true} {
		caps := bus.NativeClientCapabilities()
		if !full {
			caps.A2UI.V1.SupportedCatalogIDs = []string{a2ui.BasicCatalog}
		}
		ts.opts.Dispatch.InboundContext = &bus.InboundContext{Capabilities: caps}
		defs := ts.providerTools()
		if len(defs) != 2 {
			t.Fatal(defs)
		}
		for _, def := range defs {
			wire, err := json.Marshal(def.Function.Parameters)
			if err != nil || !strings.Contains(string(wire), a2ui.BasicCatalog) || strings.Contains(string(wire), a2ui.CustomCatalog) != full || strings.Contains(string(wire), a2ui.MCPCatalog) != full {
				t.Fatalf("leaked catalog schema: %s %v", wire, err)
			}
		}
	}
}

func TestSurfaceToolPublishesOnlyValidatedStreamBoundaries(t *testing.T) {
	registry := tools.NewToolRegistry()
	var view a2ui.State
	registry.Register(integrationtools.NewA2UITool(func(_ context.Context, p bus.Presentation, text string) error {
		d := p.(*a2ui.Delivery)
		next, _, err := (transcript.Output{Messages: d.Messages, Fallback: text}).Apply(view)
		if err == nil {
			view = next
		}
		return err
	}))
	caps := bus.NativeClientCapabilities()
	caps.A2UI.V1.SupportedCatalogIDs = []string{a2ui.BasicCatalog}
	ctx := integrationtools.WithPresentation(t.Context(), caps, nil)
	run := func(raw string, success bool) {
		t.Helper()
		var msg map[string]any
		if err := json.Unmarshal([]byte(raw), &msg); err != nil {
			t.Fatal(err)
		}
		result := registry.ExecuteAuthorizedWithContext(ctx, "render_a2ui", map[string]any{"text": "Weather", "messages": []any{msg}}, "pico", "session", nil)
		if result.IsError == success {
			t.Fatal(result.ForLLM)
		}
	}
	run(`{"version":"1.0","createSurface":{"surfaceId":"forecast","components":[{"id":"root","component":"Text","text":{"@path":"/value"}}],"dataModel":{"value":"Rain"}}}`, true)
	initial := view.Surfaces[0]
	run(`{"version":"1.0","updateComponents":{"surfaceId":"forecast","components":[{"id":"root","component":"Metric","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","value":4}]}}`, false)
	if view.Surfaces[0].Revision != initial.Revision {
		t.Fatal("rejected update changed active surface")
	}
	run(`{"version":"1.0","updateDataModel":{"surfaceId":"forecast","path":"/value","value":"Sun"}}`, true)
	if view.Surfaces[0].Revision == initial.Revision || view.Surfaces[0].DataModel()["value"] != "Sun" {
		t.Fatal("lost committed update")
	}
	run(`{"version":"1.0","deleteSurface":{"surfaceId":"forecast"}}`, true)
	if len(view.Surfaces) != 0 {
		t.Fatal("retired controls still present")
	}
}

type surfaceJournalManager struct {
	recordingChannelManager
	store session.PresentationStore
	key   string
}

func (m *surfaceJournalManager) SendMessage(ctx context.Context, msg bus.OutboundMessage) error {
	if m.sendErr != nil {
		return m.sendErr
	}
	d := msg.Presentation.(*a2ui.Delivery)
	_, err := m.store.Present(ctx, m.key, nil, &transcript.Output{Messages: d.Messages, MCP: d.MCP, Fallback: msg.Content, TurnID: msg.Context.UserRecordID})
	return err
}

func TestStoppedTurnWithdrawsOnlyItsCommittedSurfaces(t *testing.T) {
	for _, name := range []string{"mcp_local_view", "a2a_call", "render_a2ui"} {
		t.Run(name, func(t *testing.T) {
			al, agent, ts, turn := activeTurnFixture(t, 1)
			store := agent.Sessions.(session.PresentationStore)
			manager := &surfaceJournalManager{store: store, key: ts.sessionKey}
			al.channelManager = manager
			ts.channel, ts.chatID = "pico", "pico:demo"
			ts.opts.Dispatch.InboundContext = &bus.InboundContext{Channel: ts.channel, ChatID: ts.chatID, UserRecordID: "turn"}
			turn[1].ToolCalls[0].Function.Name = name
			turn[1].ToolCalls[0].Name = name
			for _, msg := range turn {
				if err := agent.Sessions.AddFullMessage(t.Context(), ts.sessionKey, msg); err != nil {
					t.Fatal(err)
				}
			}
			read := func() a2ui.State {
				v, e := store.Present(t.Context(), ts.sessionKey, nil, nil)
				if e != nil {
					t.Fatal(e)
				}
				return v.State
			}
			sendCtx := toolshared.WithToolContext(withTurnState(t.Context(), ts), ts.channel, ts.chatID)
			if name == "a2a_call" {
				sendCtx = toolshared.WithToolContext(context.WithValue(t.Context(), surfaceOwnerKey{}, ts.deliveryOwner()), ts.channel, ts.chatID)
			}
			d := &a2ui.Delivery{Messages: []a2ui.Message{[]byte(`{"version":"1.0","createSurface":{"surfaceId":"test","components":[{"component":"Text","id":"root","text":"created"}]}}`)}}
			if name == "mcp_local_view" {
				d.MCP = &a2ui.MCPResource{Server: "local", Tool: "view", URI: "ui://app/view"}
				d.Messages[0] = []byte(`{"version":"1.0","createSurface":{"surfaceId":"test","components":[{"component":"McpApp","@catalogId":"https://a2ui.org/specification/v1_0/catalogs/mcp/catalog.json","id":"root","htmlContent":"<main>app</main>"}]}}`)
			}
			manager.sendErr = context.Canceled
			if err := al.sendExternalPresentation(sendCtx, d, "test"); err == nil || ts.deliveryOwner().sent {
				t.Fatalf("failed delivery tracked: %v", err)
			}
			manager.sendErr = nil
			if err := al.sendExternalPresentation(sendCtx, d, "test"); err != nil {
				t.Fatal(err)
			}
			before := read()
			if len(before.Surfaces) != 1 {
				t.Fatalf("missing delivery: %+v", before)
			}
			if err := al.keepStoppedTurn(t.Context(), ts, nil); err != nil {
				t.Fatal(err)
			}
			after := read()
			if len(after.Surfaces) != 0 || after.Epoch != before.Epoch || after.Sequence <= before.Sequence {
				t.Fatalf("bad rollback: %+v", after)
			}
			if err := al.sendExternalPresentation(sendCtx, d, "late"); err != context.Canceled {
				t.Fatalf("accepted late surface: %v", err)
			}
		})
	}
}

func TestAsyncSurfaceDeliveryWaitsForInFlightPublication(t *testing.T) {
	ts := &turnState{}
	owner := ts.deliveryOwner()
	owner.mu.Lock()
	closed := make(chan bool, 1)
	go func() { closed <- ts.closeSurfaceDelivery() }()
	owner.sent = true
	owner.mu.Unlock()
	if !<-closed || !owner.closed {
		t.Fatal("rollback did not observe publication")
	}
}
