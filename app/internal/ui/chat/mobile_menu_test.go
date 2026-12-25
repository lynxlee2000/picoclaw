package chat

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/teststream"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (f *harness) settleSheet() {
	for range 125 {
		f.Advance(16 * time.Millisecond)
	}
	f.Frame()
}

func (f *harness) longPressText(t *testing.T, label string) {
	t.Helper()
	r, ok := f.Find(label)
	if !ok || r.W <= 0 || r.H <= 0 {
		t.Fatalf("missing %q in %q", label, f.Texts())
	}
	x, y := r.X+r.W/2, r.Y+r.H/2
	f.FingerDown(x, y)
	f.Advance(600 * time.Millisecond)
	f.Frame()
	f.FingerUp(x, y)
	f.Frame()
}

func (f *harness) longPressPick(t *testing.T, label, item string) {
	t.Helper()
	f.longPressText(t, label)
	if err := f.ChooseMenuItem(item); err != nil {
		t.Fatalf("pick menu %q on %q (menu=%q): %v", item, label, f.Menu(), err)
	}
	f.Frame()
}

func TestMobileLongPressMessageActions(t *testing.T) {
	f := newHarness(t, 375, 812, true)
	f.ready(t)
	f.pane.phone = true
	f.UsePointer(ui.PointerTouch, 1)
	f.SetInsets(44, 0, 34, 0)

	const question = "帮我看下接口耗时"
	const firstBlock = "先检查第一个服务。"
	const secondBlock = "汇总结果：正常。"
	f.receive(teststream.UserText("", "q", question)...)
	f.beginTurn("q")
	f.receive(teststream.AssistantText("q", "first", firstBlock, true)...)
	f.receive(teststream.AssistantText("q", "second", secondBlock, true)...)
	f.receive(protocol.MustStreamFrame(protocol.EventRunFinished, "", "q", protocol.RunFinishedPayload{
		RunID:   "q",
		Outcome: protocol.OutcomeFor(protocol.TurnCompleted),
		RunMetadata: protocol.RunMetadata{
			ElapsedMS: 2400,
			Usage: &protocol.UsageMeta{
				UsageTotals: protocol.UsageTotals{
					InputTokens:     1200,
					OutputTokens:    350,
					CacheReadTokens: 600,
					CostUSD:         0.012,
				},
			},
		},
	}))

	// No inline toolbar buttons under user or assistant messages on phone.
	for _, name := range []string{"复制消息", "引用消息", "本轮用量", "复制我的消息", "引用我的消息"} {
		f.checkButtons(t, name, 0)
	}

	// Short tap on a message does not open the context menu.
	r, ok := f.Find(question)
	if !ok {
		t.Fatalf("missing question %q", question)
	}
	f.FingerDown(r.X+r.W/2, r.Y+r.H/2)
	f.Advance(50 * time.Millisecond)
	f.FingerUp(r.X+r.W/2, r.Y+r.H/2)
	f.Frame()
	if got := f.Menu(); len(got) != 0 {
		t.Fatalf("short tap opened menu: %q", got)
	}

	// Long-press user message: Copy and Quote.
	f.longPressText(t, question)
	if got, want := f.Menu(), []string{"复制我的消息", "引用我的消息"}; !slices.Equal(got, want) {
		t.Fatalf("user menu = %q, want %q", got, want)
	}
	if err := f.ChooseMenuItem("复制我的消息"); err != nil {
		t.Fatal(err)
	}
	f.Frame()
	if got := f.Clipboard(); got != question {
		t.Fatalf("copied user message = %q, want %q", got, question)
	}

	f.longPressPick(t, question, "引用我的消息")
	if f.pane.input.quote != question || !f.Focused("消息") {
		t.Fatalf("quoted user message = %q, focused = %v", f.pane.input.quote, f.Focused("消息"))
	}
	f.click(t, "移除引用")

	// Long-press an earlier assistant block in the turn: copies that block's text.
	f.longPressText(t, firstBlock)
	if got, want := f.Menu(), []string{"复制消息", "引用消息"}; !slices.Equal(got, want) {
		t.Fatalf("earlier block menu = %q, want %q", got, want)
	}
	if err := f.ChooseMenuItem("复制消息"); err != nil {
		t.Fatal(err)
	}
	f.Frame()
	if got := f.Clipboard(); got != firstBlock {
		t.Fatalf("copied earlier block = %q, want %q", got, firstBlock)
	}

	// Long-press the final assistant block: Copy, Quote, and Turn Usage sheet.
	f.longPressText(t, secondBlock)
	if got, want := f.Menu(), []string{"复制消息", "引用消息", "本轮用量"}; !slices.Equal(got, want) {
		t.Fatalf("final block menu = %q, want %q", got, want)
	}
	if err := f.ChooseMenuItem("本轮用量"); err != nil {
		t.Fatal(err)
	}
	f.settleSheet()
	if !f.HasText("1.2k ↑ · 350 ↓") || !f.HasText("2.4s") {
		t.Fatalf("missing turn stats metrics in mobile sheet: %q", f.Texts())
	}
	f.Key(0, ui.KeyEscape)
	f.settleSheet()
	if f.pane.ui.mobileMenu.statsOpen {
		t.Fatal("Escape did not close mobile turn stats sheet")
	}
}

func TestMobileMenuItemsNonTextMessages(t *testing.T) {
	p := New(nil, true)
	p.SaveFile = func(string, string) (string, error) { return "", nil }
	l := locales.In("zh-Hans")

	ids := func(row timelineRow) ([]string, string) {
		target := p.mobileMessageTarget(row, l)
		if !target.hasAny() {
			return nil, ""
		}
		items := p.buildNativeMenuItems(target, l)
		out := make([]string, len(items))
		for i, item := range items {
			out[i] = item.ID
		}
		return out, target.quote
	}

	// Image-only assistant message: quote, preview, save, share (no copy/select).
	imgRow := timelineRow{message: &store.ChatMessage{
		ID:   "img-1",
		Kind: "assistant",
		Done: true,
		Media: []protocol.Attachment{{
			Type: "image", Filename: "chart.png", URL: "/pico/media/chart",
		}},
	}}
	if got, q := ids(imgRow); !slices.Equal(got, []string{"quote", "preview", "save", "share"}) || q != "[图片] chart.png" {
		t.Fatalf("image-only menu = %q quote=%q", got, q)
	}

	// Voice/audio-only assistant message: quote, play, save, share.
	audioRow := timelineRow{message: &store.ChatMessage{
		ID:   "aud-1",
		Kind: "voice",
		Done: true,
		Media: []protocol.Attachment{{
			Type: "audio", Filename: "note.mp3", URL: "/pico/media/note",
		}},
	}}
	if got, q := ids(audioRow); !slices.Equal(got, []string{"quote", "play", "save", "share"}) || q != "[语音消息] note.mp3" {
		t.Fatalf("audio-only menu = %q quote=%q", got, q)
	}

	// A2UI card with turn usage: stage, stats.
	cardRow := timelineRow{
		message: &store.ChatMessage{
			ID:      "card-1",
			Kind:    "a2ui",
			Done:    true,
			Surface: &a2ui.Surface{SurfaceID: "weather"},
		},
		footer: &replyFooter{
			usage: &store.UsageMeta{InputTokens: 100, OutputTokens: 20},
		},
	}
	if got, _ := ids(cardRow); !slices.Equal(got, []string{"stage", "stats"}) {
		t.Fatalf("a2ui card menu = %q", got)
	}

	// User attachment-only message: quote, preview, save, share.
	userFileRow := timelineRow{message: &store.ChatMessage{
		ID:   "u-file-1",
		Kind: "user",
		Media: []protocol.Attachment{{
			Type: "file", Filename: "spec.pdf", URL: "/pico/media/spec",
		}},
	}}
	if got, q := ids(userFileRow); !slices.Equal(got, []string{"quote", "preview", "save", "share"}) || q != "[文件] spec.pdf" {
		t.Fatalf("user file-only menu = %q quote=%q", got, q)
	}

	// Turn usage sheet keeps iOS chrome hidden (OverlayDepth == 1).
	p.ui.mobileMenu.statsOpen = true
	if p.OverlayDepth() != 1 {
		t.Fatalf("OverlayDepth while statsOpen = %v, want 1", p.OverlayDepth())
	}
	p.ui.mobileMenu.statsOpen = false
	if p.OverlayDepth() != 0 {
		t.Fatalf("OverlayDepth when idle = %v, want 0", p.OverlayDepth())
	}
}
