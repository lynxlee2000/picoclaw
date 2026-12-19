package integrationtools

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sipeed/picoclaw/pkg/a2a"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/genui"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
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
	var ops []genui.Op
	ctx := WithPresentation(t.Context(), *bus.NativeClientCapabilities().GenUI, func(_ context.Context, p bus.Presentation, _ string) error {
		ops = append(ops, p.(*genui.Batch).Operations...)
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
	if !strings.Contains(result.ForLLM, "mock result") || reader.reads != 1 || len(ops) != 1 || ops[0].Canvas.MCPApp.ToolInput["x"] != 1 {
		t.Fatal(result, ops)
	}
	peer := a2aPeer{name: "demo"}
	part := a2a.Part{Data: []byte(`{"updateComponents":{"surfaceId":"a","components":[{"id":"root","component":"Text","text":"ok"}]}}`)}
	out := peer.result(ctx, &a2a.Task{Status: a2a.TaskStatus{State: a2a.StateCompleted, Message: &a2a.Message{Parts: []a2a.Part{a2a.TextPart("summary"), part}}}})
	if len(ops) != 2 || ops[1].Card.Root.ID != "root" || !strings.Contains(out.ForLLM, "summary") {
		t.Fatal(out, ops)
	}
}

func TestPeerPresentationScope(t *testing.T) {
	type turnKey struct{}
	parent, cancel := context.WithCancel(context.WithValue(t.Context(), turnKey{}, true))
	parent = toolshared.WithToolContext(parent, "pico", "pico:demo")
	parent = toolshared.WithToolSessionContext(parent, "agent", "session", nil)
	var fallback string
	parent = WithPresentation(parent, *bus.DefaultGenUI(), func(_ context.Context, _ bus.Presentation, text string) error { fallback = text; return nil })
	cancel()
	ctx := watcherContext(parent)
	if ctx.Err() != nil || ctx.Value(turnKey{}) != nil || toolshared.ToolChatID(ctx) != "pico:demo" || toolshared.ToolSessionKey(ctx) != "session" || len(toolshared.GenUILibraries(ctx)) == 0 {
		t.Fatal("incorrect watcher scope")
	}
	peer := strings.Repeat("测试", 80)
	id := peerSurfaceID(peer, "a")
	if len(id) > 256 || !utf8.ValidString(id) || id != peerSurfaceID(peer, "a") || id == peerSurfaceID(peer, "b") {
		t.Fatal(id)
	}
	part := a2a.Part{Data: []byte(`{"updateComponents":{"surfaceId":"a","components":[{"id":"root","component":"Text","text":"ok"}]}}`)}
	p := a2aPeer{name: "demo"}
	p.present(ctx, &a2a.Task{ID: "debug123", Status: a2a.TaskStatus{State: a2a.StateCompleted, Message: &a2a.Message{Parts: []a2a.Part{part}}}})
	if fallback == "" || strings.Contains(fallback, "state=") || strings.Contains(fallback, "debug123") {
		t.Fatal(fallback)
	}
}
