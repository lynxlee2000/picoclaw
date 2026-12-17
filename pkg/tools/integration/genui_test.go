package integrationtools

import (
	"context"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/genui"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
)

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
