package chat

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	p "github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestGenUIEntry(t *testing.T) {
	for _, w := range []int{760, 375} {
		f := testGateway(t)
		f.startOn(t, w, 680, true, w == 375, nil)
		if w == 375 {
			f.UsePointer(ui.PointerTouch, 1)
			f.SetInsets(24, 0, 170, 0)
		}
		f.ready(t)
		pv, err := p.NewActivityFrame(
			p.EventActivitySnapshot,
			"",
			"turn",
			"pv",
			p.ActivityGenUIPreview,
			p.GenUIPreviewContent{
				PreviewID:  "one",
				Kind:       "canvas",
				CanvasKind: "svg",
				Title:      "Flow",
				Revision:   1,
				State:      "streaming",
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		f.receive(pv)
		if !f.HasText("正在构建画布…") {
			t.Fatal(f.Texts())
		}
		send := func(seq uint64, op string) {
			frame, err := p.NewActivityFrame(
				p.EventActivitySnapshot,
				"",
				"turn",
				"item",
				p.ActivityGenUIDelta,
				p.GenUIDeltaContent{Epoch: "e", Sequence: seq, PreviewID: "one", Operations: json.RawMessage(op)},
			)
			if err != nil {
				t.Fatal(err)
			}
			f.receive(frame)
		}
		send(1, `[{"kind":"upsert_canvas","instanceId":"one","id":"flow","title":"Flow","canvas":{"kind":"svg","source":"<svg/>","summary":"Flow chart"}}]`)
		if !f.HasText("Flow chart") || f.pane.store.Snapshot().ActiveStageItemID != "" {
			t.Fatal(f.Texts())
		}
		f.Frame()
		f.click(t, "在舞台打开")
		if f.pane.store.Snapshot().ActiveStageItemID != "one" {
			t.Fatal("open")
		}
		send(2, `[{"kind":"upsert_card","instanceId":"two","id":"details","title":"Details","card":{"root":{"type":"Text","props":{"text":"Tree text"}}}}]`)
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
