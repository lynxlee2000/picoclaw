package integrationtools

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/genui"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

func TestGenUIRoutingGuidance(t *testing.T) {
	desc := NewRenderCanvasTool().Description()
	for _, term := range []string{"svg/mermaid", "only when render_card", "id + edits", "Do not mirror with send_file"} {
		if !strings.Contains(desc, term) {
			t.Errorf("missing %q in %q", term, desc)
		}
	}
	caps := bus.NativeClientCapabilities()
	for _, tool := range []GenUISkillTool{{Card: true}, {Canvas: true}, {}} {
		got := tool.ClientGuidance(caps, false)
		for hint, want := range map[string]bool{
			"genui-charts (dashboards":    tool.Card,
			"genui-workspace (split/tree": tool.Card,
			"genui-forms (controls":       tool.Card,
			"genui-canvas (diagrams":      tool.Canvas,
		} {
			if strings.Contains(got, hint) != want {
				t.Errorf("%+v: expected %q visible=%v in %q", tool, hint, want, got)
			}
		}
	}
}

func TestGenUITools(t *testing.T) {
	for _, tc := range []struct {
		tool *RenderTool
		args map[string]any
		kind genui.OpKind
	}{
		{NewRenderCardTool(), map[string]any{"card": map[string]any{"root": map[string]any{"type": "Divider"}}}, genui.OpUpsertCard},
		{NewRenderCardTool(), map[string]any{"id": "x", "mode": "patch", "patches": []any{map[string]any{"path": "/n", "value": 3}}}, genui.OpPatchCard},
		{NewRenderCanvasTool(), map[string]any{"id": "x", "kind": "html", "source": "<p>demo</p>"}, genui.OpUpsertCanvas},
		{NewRenderCanvasTool(), map[string]any{"id": "x", "edits": []any{map[string]any{"old_text": "a", "new_text": "b"}}}, genui.OpPatchCanvas},
	} {
		if tc.tool.RequiredCapabilities(bus.TextOnlyCapabilities()) || !tc.tool.RequiredCapabilities(bus.NativeClientCapabilities()) {
			t.Fatal(tc.kind)
		}
		calls := 0
		tc.tool.SetSendCallback(func(_ context.Context, p bus.Presentation, text string) error {
			calls++
			b := p.(*genui.Batch)
			if b.PreviewID != "p" || text != "fallback" || b.Operations[0].Kind != tc.kind || b.Operations[0].ID == "" {
				t.Fatal(b)
			}
			return nil
		})
		ctx := toolshared.WithGenUIPreviewID(t.Context(), "p")
		if !tc.tool.Execute(ctx, tc.args).IsError {
			t.Fatal("missing fallback")
		}
		tc.args["fallback_text"] = "fallback"
		if r := tc.tool.Execute(ctx, tc.args); r.IsError || calls != 1 {
			t.Fatal(tc.kind, r)
		}
	}
}

func TestGenUIAuditBeforeSend(t *testing.T) {
	calls := 0
	send := func(_ context.Context, p bus.Presentation, _ string) error {
		calls++
		c := p.(*genui.Batch).Operations[0].Canvas
		if c == nil || c.Chrome != "frameless" || c.Placement != "inline" || c.MaxHeight != 320 {
			t.Fatal(c)
		}
		return nil
	}
	card := NewRenderCardTool()
	card.SetSendCallback(send)
	if r := card.Execute(t.Context(), map[string]any{"fallback_text": "text", "card": map[string]any{"root": map[string]any{"type": "Text", "props": map[string]any{"text": "{{ /missing }}"}}}}); !r.IsError || !strings.Contains(r.ForLLM, "card.data") {
		t.Fatal(r)
	}
	canvas := NewRenderCanvasTool()
	canvas.SetSendCallback(send)
	args := map[string]any{"id": "demo", "kind": "html", "source": `<script src="/_pico/lib/chart.min.js"></script>`, "libs": []string{"chart"}, "placement": "inline", "chrome": "frameless", "maxHeight": 320, "title": "Title", "fallback_text": "Title"}
	if r := canvas.Execute(t.Context(), args); !r.IsError || calls != 0 {
		t.Fatal(r, calls)
	}
	ctx := WithPresentation(t.Context(), bus.GenUIClientCap{Libs: []string{"chart"}}, nil)
	if r := canvas.Execute(ctx, args); r.IsError || !r.Silent || calls != 1 || !strings.Contains(r.ForLLM, "CARD_EMPTY_FALLBACK") {
		t.Fatal(r, calls)
	}
}

func TestGenUIPatchAuditIsAtomic(t *testing.T) {
	var view genui.Snapshot
	tool := NewRenderCanvasTool()
	tool.SetSendCallback(func(_ context.Context, p bus.Presentation, text string) error {
		b := p.(*genui.Batch)
		out := transcript.Output{Operations: b.Operations, CheckUpdate: b.CheckUpdate, Text: text, CreatedAt: time.Now()}
		next, _, err := out.Apply(view)
		if err == nil {
			view = next
		}
		return err
	})
	if r := tool.Execute(t.Context(), map[string]any{"id": "demo", "kind": "html", "source": "<script>let n=1</script>", "fallback_text": "n=1"}); r.IsError {
		t.Fatal(r)
	}
	patch := func(replacement string) *toolshared.ToolResult {
		return tool.Execute(t.Context(), map[string]any{"id": "demo", "edits": []genui.Edit{{OldText: "let n=1", NewText: replacement}}, "fallback_text": "updated"})
	}
	if r := patch("document.write(1)"); !r.IsError || !strings.Contains(r.ForLLM, "CANVAS_BROKEN_SCRIPT") || view.Sequence != 1 {
		t.Fatal(r, view)
	}
	if r := patch("let n=2 // TODO"); r.IsError || !strings.Contains(r.ForLLM, "PLACEHOLDER") || view.Sequence != 2 {
		t.Fatal(r, view)
	}
}
