package chat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/teststream"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestEarlierMessagesPreserveReadingPositionAndDraft(t *testing.T) {
	for _, device := range []struct {
		w, h  int
		phone bool
	}{{760, 530, false}, {375, 812, true}} {
		t.Run(fmt.Sprintf("%dx%d", device.w, device.h), func(t *testing.T) {
			f := testGateway(t, protocol.SessionSummary{Key: "pages", ChatID: "main", Channel: "pico"})
			var attempts atomic.Int32
			f.mux.HandleFunc("/v1/sessions/pages", func(w http.ResponseWriter, r *http.Request) {
				start, end := 20, 120
				page := protocol.SessionDetail{NextBefore: start}
				if before := r.URL.Query().Get("before"); before != "" {
					if before != "20" {
						t.Errorf("cursor: %q", before)
					}
					if attempts.Add(1) == 1 {
						http.Error(w, "retry", http.StatusServiceUnavailable)
						return
					}
					start, end = 0, 20
					page.NextBefore = 0
				}
				for i := start; i < end; i++ {
					page.Messages = append(
						page.Messages,
						protocol.Message{
							ID:              fmt.Sprint("q", i),
							Role:            "user",
							Content:         fmt.Sprintf("第 %03d 条记录", i),
							MessageMetadata: protocol.MessageMetadata{Index: i},
						},
					)
				}
				_ = json.NewEncoder(w).Encode(page)
			})
			f.startOn(t, device.w, device.h, true, device.phone, nil)
			if device.phone {
				f.UsePointer(ui.PointerTouch, 1)
				f.SetInsets(44, 0, 260, 0)
			}
			f.ready(t)
			f.click(t, "消息")
			f.Type("草稿")
			f.pane.ui.list.ScrollTo(0, ui.Start)
			f.Frame()
			f.Advance(time.Second)
			const label = "加载更早的消息"
			if !f.HasText(label) {
				t.Fatalf("history control missing: %q", f.Texts())
			}
			f.click(t, label)
			f.wait(t, func() bool { return f.pane.snapshot.HistoryFailed })
			if !f.HasText("第 020 条记录") || !f.pane.snapshot.CanSend {
				t.Fatalf("page failure removed history: %q", f.Texts())
			}
			f.click(t, "重试")
			f.wait(t, func() bool { return len(f.pane.snapshot.Messages) == 120 && !f.pane.snapshot.HistoryBusy })
			f.Advance(time.Second)
			if !f.HasText("第 020 条记录") {
				t.Fatalf("lost scroll anchor: %q", f.Texts())
			}
			if got := f.pane.input.Draft().String(); got != "草稿" {
				t.Fatalf("lost draft: %q", got)
			}
			f.pane.ui.list.ScrollTo(0, ui.Start)
			f.Frame()
			f.Advance(time.Second)
			if !f.HasText("第 000 条记录") || f.HasText(label) {
				t.Fatalf("unexpected first page: %q", f.Texts())
			}
		})
	}
}

func TestHistoryImagesLoadInViewAndRetireOnClear(t *testing.T) {
	const count = 48
	for _, device := range []struct {
		w, h  int
		phone bool
	}{{760, 530, false}, {375, 812, true}} {
		t.Run(fmt.Sprintf("%dx%d", device.w, device.h), func(t *testing.T) {
			f := testGateway(t, protocol.SessionSummary{Key: "album", ChatID: "main", Channel: "pico"})
			url := func(i int) string { return fmt.Sprintf("/pico/media/picture-%d", i) }
			var page protocol.SessionDetail
			for i := range count {
				page.Messages = append(page.Messages, protocol.Message{
					ID: fmt.Sprint("photo-", i), Role: "assistant", MessageMetadata: protocol.MessageMetadata{
						Index: i,
						Attachments: []protocol.Attachment{
							{Type: "image", URL: url(i), Filename: fmt.Sprintf("%d.png", i)},
						},
					},
				})
			}
			f.mux.HandleFunc("GET /v1/sessions/album", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(page) })
			png := sampleIllustrationPNG(t, 320, 220)
			var fetched, running, peak atomic.Int32
			f.mux.HandleFunc("GET /pico/media/{id}", func(w http.ResponseWriter, r *http.Request) {
				fetched.Add(1)
				n := running.Add(1)
				defer running.Add(-1)
				for current := peak.Load(); n > current && !peak.CompareAndSwap(current, n); current = peak.Load() {
				}
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(png)
			})
			f.startOn(t, device.w, device.h, true, device.phone, nil)
			if device.phone {
				f.UsePointer(ui.PointerTouch, 1)
				f.SetInsets(44, 0, 190, 0)
			}
			f.ready(t)
			cache := &f.pane.media
			loaded := func(i int) bool { e := cache.images[url(i)]; return e != nil && e.picture.Valid() }
			f.Frame()
			f.Advance(time.Second)
			f.wait(t, func() bool { return loaded(count - 1) })
			if loaded(0) || fetched.Load() >= count/2 {
				t.Fatalf("fetched %d of %d on open", fetched.Load(), count)
			}
			for _, i := range []int{0, 10, 20, 30, 40, 0} {
				f.pane.ui.list.ScrollTo(i, ui.Start)
				f.Frame()
				f.Advance(time.Second)
				f.Frame()
				f.wait(t, func() bool { return loaded(i) })
				if len(cache.images) > maxCachedImages || cache.loading > maxImageLoads {
					t.Fatalf("cache=%d loads=%d", len(cache.images), cache.loading)
				}
			}
			if peak.Load() > maxImageLoads {
				t.Fatalf("%d concurrent downloads", peak.Load())
			}
			f.pane.ui.sent["removed"] = sentMessage{quote: "retire"}
			f.receive(teststream.SessionCleared("clear"))
			f.wait(t, func() bool { return cache.loading == 0 })
			if len(cache.images) != 0 || len(f.pane.ui.sent) != 0 {
				t.Fatal("cleared history retained previews")
			}
			t.Logf("total requests after scrolling=%d, peak in flight=%d", fetched.Load(), peak.Load())
		})
	}
}

func TestEarlierHistoryExtendsOpenTurn(t *testing.T) {
	f := testGateway(t, protocol.SessionSummary{Key: "old-turn", ChatID: "main", Channel: "pico"})
	start := time.Date(2026, 11, 25, 14, 32, 0, 0, time.Local)
	toolTime, end := start.Add(9*time.Second), start.Add(12*time.Second)
	f.mux.HandleFunc("/v1/sessions/old-turn", func(w http.ResponseWriter, r *http.Request) {
		page := protocol.SessionDetail{}
		if r.URL.Query().Get("before") == "" {
			// The first page begins in the middle of a turn.
			page.NextBefore = 2
			calls := protocol.Message{
				ID:              "batch",
				Role:            "assistant",
				MessageMetadata: protocol.MessageMetadata{TurnID: "q", CreatedAt: &toolTime},
			}
			for i := range 8 {
				id := fmt.Sprint(i)
				calls.ToolCalls = append(
					calls.ToolCalls,
					protocol.SessionToolCall{ID: id, ToolFunction: protocol.ToolFunction{Name: "read_" + id}},
				)
			}
			page.Messages = append(page.Messages, calls)
			for _, call := range calls.ToolCalls {
				page.Messages = append(
					page.Messages,
					protocol.Message{
						Role:            "tool",
						ToolCallID:      call.ID,
						Content:         "output-" + call.ID,
						MessageMetadata: protocol.MessageMetadata{TurnID: "q", State: "done"},
					},
				)
			}
			page.Messages = append(
				page.Messages,
				protocol.Message{
					ID:      "answer",
					Role:    "assistant",
					Content: "已核对。",
					MessageMetadata: protocol.MessageMetadata{
						TurnID:     "q",
						TurnStatus: protocol.TurnCompleted,
						CreatedAt:  &end,
					},
				},
			)
		} else {
			page.Messages = []protocol.Message{
				{
					ID:              "q",
					Role:            "user",
					Content:         "请核对文件。",
					MessageMetadata: protocol.MessageMetadata{TurnID: "q", CreatedAt: &start},
				},
				{
					ID:              "first:thought",
					Role:            "reasoning",
					Content:         "查看每个文件。",
					MessageMetadata: protocol.MessageMetadata{TurnID: "q"},
				},
			}
		}
		_ = json.NewEncoder(w).Encode(page)
	})
	f.start(t, 760, 530, true, nil)
	f.ready(t)
	if heading := f.openWork(t); heading != "工作了 3 秒" {
		t.Fatalf("unexpected partial duration: %q", heading)
	}
	f.click(t, "read_0")
	f.Advance(time.Second)
	f.pane.ui.list.ScrollTo(0, ui.Start)
	f.Frame()
	f.Advance(time.Second)
	f.click(t, "加载更早的消息")
	f.wait(t, func() bool { return f.pane.snapshot.HistoryBefore == 0 && !f.pane.snapshot.HistoryBusy })
	f.Advance(time.Second)
	fold, ok := f.AccessByRole(ui.RoleDisclosure, "工作了 12 秒")
	if !ok || !fold.Expanded || fold.Bounds.H == 0 || !f.HasText("思考过程") || !f.HasText("output-0") || !f.HasText("14:32") {
		t.Fatalf("loading the prompt lost the open turn or tool: %+v %q", fold, f.Texts())
	}
}
