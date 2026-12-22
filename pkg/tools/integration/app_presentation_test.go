package integrationtools

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sipeed/picoclaw/pkg/a2a"
	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

type appReader struct {
	MockMCPManager
	reads int
}

func (r *appReader) ReadResource(_ context.Context, server, uri string) (*mcp.ReadResourceResult, error) {
	r.reads++
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: "text/html", Text: "<main/>"}}}, nil
}
func TestAppPresentation(t *testing.T) {
	var ops []*a2ui.Delivery
	ctx := WithPresentation(t.Context(), bus.NativeClientCapabilities(), func(_ context.Context, p bus.Presentation, _ string) error {
		ops = append(ops, p.(*a2ui.Delivery))
		return nil
	})
	reader := &appReader{}
	tool := NewMCPTool(reader, "local", &mcp.Tool{Name: "view", Meta: mcp.Meta{"ui": map[string]any{"resourceUri": "ui://app/view", "visibility": []string{"model"}}}})
	if tool.AppTarget("local", "view") {
		t.Fatal("model-only tool exposed")
	}
	tool.Execute(t.Context(), nil)
	if reader.reads != 0 {
		t.Fatal("fetched for text-only client")
	}
	result := tool.Execute(ctx, map[string]any{"x": 1})
	if !strings.Contains(result.ForLLM, "mock result") || reader.reads != 1 || len(ops) != 1 || ops[0].MCP == nil || ops[0].MCP.Server != "local" {
		t.Fatal(result, ops)
	}
	surface, err := a2ui.DecodeSurface(ops[0].Messages)
	if err != nil || a2ui.Resolve(surface.DataModel(), "/input/x") != float64(1) || a2ui.Resolve(surface.DataModel(), "/result/content/0/text") != "mock result" {
		t.Fatalf("missing app input/result: %v %v", surface.DataModel(), err)
	}
	peer := a2aPeer{name: "demo"}
	part := a2a.Part{Data: []byte(`{"version":"1.0","updateComponents":{"surfaceId":"a","components":[{"id":"root","component":"Text","text":"ok"}]}}`)}
	out := peer.result(ctx, &a2a.Task{Status: a2a.TaskStatus{State: a2a.StateCompleted, Message: &a2a.Message{Parts: []a2a.Part{a2a.TextPart("summary"), part}}}})
	if len(ops) != 2 || !strings.Contains(string(ops[1].Messages[0]), peerSurfaceID("demo", "", "a")) || !strings.Contains(out.ForLLM, "summary") {
		t.Fatal(out, ops)
	}
}

func TestPeerPresentationScope(t *testing.T) {
	type turnKey struct{}
	parent, cancel := context.WithCancel(context.WithValue(t.Context(), turnKey{}, true))
	parent = toolshared.WithToolContext(parent, "pico", "pico:demo")
	parent = toolshared.WithToolSessionContext(parent, "agent", "session", nil)
	var fallback string
	parent = WithPresentation(parent, bus.NativeClientCapabilities(), func(_ context.Context, _ bus.Presentation, text string) error { fallback = text; return nil })
	cancel()
	ctx := watcherContext(parent)
	if ctx.Err() != nil || ctx.Value(turnKey{}) != nil || toolshared.ToolChatID(ctx) != "pico:demo" || toolshared.ToolSessionKey(ctx) != "session" || !ctx.Value(presentationKey{}).(presentation).caps.HasA2UI() {
		t.Fatal("incorrect watcher scope")
	}
	peer := strings.Repeat("测试", 80)
	id := peerSurfaceID(peer, "task", "a")
	if len(id) > 128 || !utf8.ValidString(id) || id != peerSurfaceID(peer, "task", "a") || id == peerSurfaceID(peer, "task", "b") {
		t.Fatal(id)
	}
	part := a2a.Part{Data: []byte(`{"version":"1.0","updateComponents":{"surfaceId":"a","components":[{"id":"root","component":"Text","text":"ok"}]}}`)}
	p := a2aPeer{name: "demo"}
	p.present(ctx, &a2a.Task{ID: "debug123", Status: a2a.TaskStatus{State: a2a.StateCompleted, Message: &a2a.Message{Parts: []a2a.Part{part}}}})
	if fallback == "" || strings.Contains(fallback, "state=") || strings.Contains(fallback, "debug123") {
		t.Fatal(fallback)
	}
}

func TestPeerTaskResultsRemainIsolatedAcrossRepeatedPolling(t *testing.T) {
	var state a2ui.State
	var commits int
	ctx := WithPresentation(t.Context(), bus.NativeClientCapabilities(), func(_ context.Context, p bus.Presentation, text string) error {
		next, record, err := (transcript.Output{Messages: p.(*a2ui.Delivery).Messages, Fallback: text}).Apply(state)
		if err != nil {
			t.Fatal(err)
		}
		if record.Presentation != nil {
			commits++
		}
		state = next
		return nil
	})
	present := func(peer, task, kind string) {
		p := a2aPeer{name: peer}
		data := `{"version":"1.0","createSurface":{"surfaceId":"x","components":[{"id":"root","component":"Text","text":"ok"}]}}`
		if kind == "delete" {
			data = `{"version":"1.0","deleteSurface":{"surfaceId":"x"}}`
		}
		p.present(ctx, &a2a.Task{ID: task, Status: a2a.TaskStatus{State: a2a.StateCompleted, Message: &a2a.Message{Parts: []a2a.Part{{Data: []byte(data)}}}}})
	}
	present("alice", "x:y", "create")
	if len(state.Surfaces) != 1 {
		t.Fatal(state)
	}
	original := state.Surfaces[0]
	present("alice", "x:y", "create")
	if commits != 1 || state.Surfaces[0].Revision != original.Revision {
		t.Fatal("replayed a completed task")
	}
	present("alice:x", "y", "create")
	present("alice", "z", "create")
	if len(state.Surfaces) != 3 {
		t.Fatal("peer and task IDs collided")
	}
	present("alice", "z", "delete")
	if len(state.Surfaces) != 2 || state.Surfaces[0].Revision != original.Revision {
		t.Fatal("removed another peer's surface")
	}
	if supportedMessages(bus.NativeClientCapabilities(), []a2ui.Message{[]byte(`{"deleteSurface":{"surfaceId":"` + original.SurfaceID + `"}}`)}, false) {
		t.Fatal("model may delete peer-owned result")
	}
}
