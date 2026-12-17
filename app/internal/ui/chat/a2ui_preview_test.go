package chat

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/teststream"
	"github.com/sipeed/picoclaw/pkg/a2ui"
)

func TestCardProgressivePreviewPromotesInPlace(t *testing.T) {
	t.Run("desktop minimum size", func(t *testing.T) {
		exerciseProgressivePreview(t, newHarness(t, 760, 530, true))
	})
	t.Run("mobile touch layout", func(t *testing.T) {
		f := newHarness(t, 390, 780, true)
		f.UsePointer(ui.PointerTouch, 1)
		f.SetInsets(44, 0, 0, 0)
		exerciseProgressivePreview(t, f)
	})
}

func exerciseProgressivePreview(t *testing.T, f *harness) {
	t.Helper()
	f.ready(t)
	f.beginTurn("turn-preview")

	// Frame 1: only partial title has streamed so far.
	pv1, ok := a2ui.CompilePreview(`{"layout":[{"component":"Text","text":"## Deploy Plan\nPreparing`, "pv1", "", 1)
	if !ok {
		t.Fatal("CompilePreview frame 1 failed")
	}
	f.receive(teststream.A2UIPreview("turn-preview", "pv1", "", "streaming", 1, pv1.Surface))
	if !f.HasText("Deploy Plan") || !f.HasText("Preparing") {
		t.Fatalf("expected first streamed preview text, got %q", f.Texts())
	}
	if f.HasText("Ship Release") {
		t.Fatalf("button should not exist before streamed, got %q", f.Texts())
	}

	// Frame 2: full text + action button arrive in preview; button must be disabled/non-submitting.
	pv2, ok := a2ui.CompilePreview(`{"layout":[{"component":"Text","text":"## Deploy Plan\nReady to ship."},{"component":"Button","text":"Ship Release","event":"ship"}]}`, "pv1", "", 2)
	if !ok {
		t.Fatal("CompilePreview frame 2 failed")
	}
	f.receive(teststream.A2UIPreview("turn-preview", "pv1", "", "streaming", 2, pv2.Surface))
	if !f.HasText("Ready to ship.") || !f.HasText("Ship Release") {
		t.Fatalf("expected progressive button and updated text, got %q", f.Texts())
	}
	btn, ok := f.AccessByRole(ui.RoleButton, "Ship Release")
	if !ok || !btn.Disabled {
		t.Fatalf("preview button must be disabled while streaming: ok=%v info=%+v", ok, btn)
	}
	f.click(t, "Ship Release")
	f.Frame()
	select {
	case unexpected := <-f.sent:
		t.Fatalf("preview button submitted action %+v", unexpected)
	default:
	}

	// Frame 3: authoritative committed delta promotes the preview card in place.
	f.receive(teststream.A2UIDeltaWithPreview("turn-preview", "ui-final", "live", 1, []map[string]any{
		{
			"version": a2ui.Version,
			"createSurface": map[string]any{
				"surfaceId":  "deploy-plan",
				"instanceId": "inst-deploy",
				"catalogId":  a2ui.PicoClawCatalogID,
				"components": []map[string]any{
					{"id": "root", "component": "Card", "child": "body"},
					{"id": "body", "component": "Column", "children": []string{"t1", "b1"}},
					{"id": "t1", "component": "Text", "text": "## Deploy Plan\nReady to ship."},
					{
						"id": "b1", "component": "Button", "child": "b1_lbl", "variant": "primary",
						"action": map[string]any{"event": map[string]any{"name": "ship"}},
					},
					{"id": "b1_lbl", "component": "Text", "text": "Ship Release"},
				},
			},
		},
	}, "Deploy Plan", "pv1"))
	f.completeTurn("turn-preview")

	if got := len(f.pane.store.Snapshot().Messages); got != 1 {
		t.Fatalf("expected 1 promoted message row, got %d", got)
	}
	if got := len(f.pane.ui.surfaces); got != 1 {
		t.Fatalf("expected stale preview surface state to be released, got %d surfaces", got)
	}
	btn, ok = f.AccessByRole(ui.RoleButton, "Ship Release")
	if !ok || btn.Disabled {
		t.Fatalf("committed button should now be enabled: ok=%v info=%+v", ok, btn)
	}
	f.click(t, "Ship Release")
	f.Frame()
	select {
	case sent := <-f.sent:
		if sent.Type != "interaction.submit" {
			t.Fatalf("sent frame type = %q, want interaction.submit", sent.Type)
		}
		f.receive(teststream.InteractionDone(sent.ID))
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for interaction.submit after promotion")
	}

	// Frame 4: updating an existing card overlays preview in place and reverts cleanly on clear.
	f.beginTurn("turn-update")
	pvUpdate, ok := a2ui.CompilePreview(`{"surface_id":"deploy-plan","layout":[{"component":"Text","text":"## Updating Deployment\nChecking canary..."}]}`, "pv2", "", 1)
	if !ok {
		t.Fatal("CompilePreview update failed")
	}
	f.receive(teststream.A2UIPreview("turn-update", "pv2", "deploy-plan", "streaming", 1, pvUpdate.Surface))
	if !f.HasText("Checking canary...") || f.HasText("Ready to ship.") {
		t.Fatalf("expected existing card to display streaming overlay, got %q", f.Texts())
	}
	f.receive(teststream.A2UIPreview("turn-update", "pv2", "deploy-plan", "clear", 2, nil))
	f.completeTurn("turn-update")
	if !f.HasText("Ready to ship.") || f.HasText("Checking canary...") {
		t.Fatalf("expected existing card to revert cleanly after clear, got %q", f.Texts())
	}
}
