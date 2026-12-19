package stage

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/genui"
)

func TestStaticSVGAndHeight(t *testing.T) {
	h := New(nil)
	doc := &genui.CanvasDoc{Kind: genui.CanvasSVG, Placement: genui.PlacementInline, MaxHeight: 200, Source: `<svg viewBox="0 0 20 20"><circle cx="10" cy="10" r="8"/></svg>`}
	i := genui.Item{InstanceID: "demo", Title: "No fixed toolbar", Revision: 1, Canvas: doc}
	tt := ui.NewTester(func(c *ui.Context) { h.RenderInline(c, i, false, nil) }, 390, 844)
	tt.Frame()
	if staticSVG(doc) == nil || len(h.inline) != 0 || len(h.inlineOrder) != 0 || tt.HasText(i.Title) || inlineHeight(doc, 500) != 200 || inlineHeight(doc, 40) != 120 {
		t.Fatal(tt.Texts())
	}
	for _, source := range []string{"<bad", "<svg><animate/></svg>", "<svg><foreignObject/></svg>"} {
		doc.Source = source
		if staticSVG(doc) != nil {
			t.Fatal(source)
		}
	}
}

func TestInlineHeightAcrossRevisions(t *testing.T) {
	h := New(nil)
	item := genui.Item{InstanceID: "demo", Revision: 1, Canvas: &genui.CanvasDoc{Kind: genui.CanvasHTML}}
	tt := ui.NewTester(func(c *ui.Context) { h.RenderInline(c, item, false, nil) }, 760, 530)
	tt.Frame()
	slot := h.slots[item.InstanceID]
	slot.height = 640
	tt.Frame()
	if slot.height != 640 {
		t.Fatal("lost measured height on redraw")
	}
	item.Revision++
	tt.Frame()
	if slot.height != defaultInlineH {
		t.Fatal("new revision inherited previous height")
	}
}

func TestFrozenSlotsStayDormant(t *testing.T) {
	h := New(nil)
	th, _ := theme.Build(false)
	rows := map[string]*inlineSlot{}
	for j := range 12 {
		key := fmt.Sprint(j)
		h.evictInlineIfNeeded()
		h.inline[key] = &inlineSlot{key: key, height: 237, parsed: true, parsedRev: 1}
		rows[key] = h.inline[key]
		h.touchInline(key)
		if len(h.inlineOrder) > maxInlineViews {
			t.Fatal(h.inlineOrder)
		}
	}
	for range 4 {
		for j := range 12 - maxInlineViews {
			key := fmt.Sprint(j)
			slot := rows[key]
			if h.inline[key] != nil {
				t.Fatal("evicted slot retained")
			}
			h.prepareSlot(slot, genui.Item{InstanceID: key, Revision: 1, Canvas: &genui.CanvasDoc{Kind: "html"}}, false, th)
			if !slot.frozen || slot.height != 237 || slot.view != nil {
				t.Fatal(key)
			}
		}
	}
	if strings.Join(h.inlineOrder, ",") != "9,10,11" {
		t.Fatal(h.inlineOrder)
	}
}

func TestErrorFix(t *testing.T) {
	h := New(nil)
	d := document{token: "current", item: genui.Item{InstanceID: "one", Revision: 4}}
	h.errors[d.token] = "plot failed"
	var sent string
	h.sendFix = func(s string) <-chan store.Result[string] {
		sent = s
		done := make(chan store.Result[string], 1)
		done <- store.Result[string]{Err: fmt.Errorf("offline")}
		close(done)
		return done
	}
	tt := ui.NewTester(func(c *ui.Context) { h.errorBanner(c, d) }, 390, 160)
	tt.Frame()
	if err := tt.Click("Fix with AI"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	if !strings.Contains(sent, `"revision":4`) || !strings.Contains(sent, "plot failed") || tt.HasText("plot failed") {
		t.Fatal(sent, tt.Texts())
	}
}

func TestHistoryDoesNotAdoptStream(t *testing.T) {
	h := New(nil)
	live := &inlineSlot{key: "active", streaming: true}
	h.inline[live.key] = live
	h.touchInline(live.key)
	tt := ui.NewTester(func(c *ui.Context) {
		h.RenderInline(c, genui.Item{InstanceID: "past", Canvas: &genui.CanvasDoc{Kind: "html"}}, false, nil)
	}, 760, 530)
	tt.Frame()
	if h.inline["active"] != live || live.key != "active" || !live.streaming {
		t.Fatal("history stole preview")
	}
	h.inline["past"] = &inlineSlot{key: "past"}
	h.touchInline("past")
	h.Prune("active")
	if len(h.inline) != 1 || len(h.inlineOrder) != 1 || h.inlineOrder[0] != "past" {
		t.Fatal(h.inlineOrder)
	}
	h.errors["stale"] = "failed"
	h.Reset()
	if len(h.inline)+len(h.inlineOrder)+len(h.errors) != 0 {
		t.Fatal("session retained")
	}
}
