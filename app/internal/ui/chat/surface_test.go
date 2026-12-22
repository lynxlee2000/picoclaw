package chat

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	p "github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestSurfaceEntry(t *testing.T) {
	for _, w := range []int{760, 375} {
		f := testGateway(t)
		f.startOn(t, w, 680, true, w == 375, nil)
		if w == 375 {
			f.UsePointer(ui.PointerTouch, 1)
			f.SetInsets(24, 0, 170, 0)
		}
		f.ready(t)
		send := func(id, text string) {
			raw, _ := json.Marshal(map[string]any{"version": "1.0", "createSurface": map[string]any{"surfaceId": id, "components": []map[string]any{{"id": "root", "component": "Text", "text": text}}}})
			frame, e := p.NewActivityFrame(p.EventActivitySnapshot, "", "turn", "surface:"+id, p.ActivityA2UISurface, p.A2UISurfaceContent{Revision: "v1", Operations: []json.RawMessage{raw}})
			if e != nil {
				t.Fatal(e)
			}
			f.receive(frame)
		}
		send("one", "Flow chart")
		if !f.HasText("Flow chart") || f.pane.store.StageItem() != nil {
			t.Fatal(f.Texts())
		}
		f.Frame()
		f.click(t, "在舞台打开")
		if item := f.pane.store.StageItem(); item == nil || item.SurfaceID != "one" {
			t.Fatal("open")
		}
		send("two", "Tree text")
		if !f.HasText("Tree text") {
			t.Fatal(f.Texts())
		}
	}
}

func TestCanvasSessionChanged(t *testing.T) {
	old := store.Snapshot{ActiveGatewayID: "one", ActiveSession: p.SessionSummary{ChatID: "chat"}, Messages: []*store.ChatMessage{{}}}
	if canvasSessionChanged(old, old) {
		t.Fatal("same session")
	}
	next := old
	next.Messages = nil
	if !canvasSessionChanged(old, next) {
		t.Fatal("clear")
	}
	next = old
	next.ActiveSession.ChatID = "other"
	if !canvasSessionChanged(old, next) {
		t.Fatal("switch")
	}
}

func TestReconnectKeepsLiveSurfaceDraftAndStage(t *testing.T) {
	f := testGateway(t)
	f.startOn(t, 760, 680, true, false, nil)
	f.ready(t)
	raw := json.RawMessage(`{"version":"1.0","createSurface":{"surfaceId":"form","components":[{"id":"root","component":"Column","children":["field","echo"]},{"id":"field","component":"TextField","label":"Name","value":{"@path":"/name"}},{"id":"echo","component":"Text","text":{"@call":"formatString","args":{"value":"Draft ${/name}"}}}],"dataModel":{"name":""}}}`)
	frame, err := p.NewActivityFrame(p.EventActivitySnapshot, "", "turn", "surface:form", p.ActivityA2UISurface, p.A2UISurfaceContent{Revision: "first", Operations: []json.RawMessage{raw}})
	if err != nil {
		t.Fatal(err)
	}
	f.receive(frame)
	b := f.bounds(t, ui.RoleTextField, "Name")
	f.ClickAt(b.X+8, b.Y+b.H/2)
	f.Type("Keepsake")
	f.click(t, "在舞台打开")
	for _, ids := range []*[]string{nil, {"form"}} {
		f.receive(p.MustStreamFrame(p.FrameServerHello, "", "", p.ServerHelloPayload{ProtocolVersion: p.StreamProtocolVersion, ActiveSurfaceIDs: ids}), frame)
		if !f.HasText("Draft Keepsake") || f.pane.store.StageItem() == nil {
			t.Fatal(ids, f.Texts())
		}
	}
	f.receive(p.MustStreamFrame(p.FrameServerHello, "", "", p.ServerHelloPayload{ProtocolVersion: p.StreamProtocolVersion, ActiveSurfaceIDs: &[]string{}}))
	if f.HasText("Draft Keepsake") || f.pane.store.StageItem() != nil || len(f.pane.ui.surfaces) > 0 {
		t.Fatal("stale draft", f.Texts())
	}
}
