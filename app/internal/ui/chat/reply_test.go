package chat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/teststream"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (f *harness) checkButtons(t *testing.T, name string, want int) {
	t.Helper()
	count := 0
	for _, item := range f.AccessAll() {
		if item.Role == ui.RoleButton && item.Name == name {
			count++
		}
	}
	if count != want {
		t.Errorf("%q buttons = %d, want %d", name, count, want)
	}
}

func TestReplyActionsAfterCard(t *testing.T) {
	for _, size := range []struct{ w, h int }{{1280, 800}, {760, 530}, {375, 812}} {
		t.Run(fmt.Sprint(size.w), func(t *testing.T) {
			f := testGateway(t)
			phone := size.w == 375
			f.startOn(t, size.w, size.h, true, phone, nil)
			if phone {
				f.UsePointer(ui.PointerTouch, 1)
				f.SetInsets(44, 0, 260, 0)
			}
			f.ready(t)
			f.SetDark(true)
			const question = "用 HTML 渲染"
			const first, second = "我会保留原卡片。", "已生成**天气卡**。"
			f.receive(teststream.UserText("", "q", question)...)
			f.beginTurn("q")
			f.receive(teststream.AssistantText("q", "first", first, true)...)
			f.receive(teststream.AssistantText("q", "second", second, true)...)
			card, err := protocol.NewActivityFrame(
				protocol.EventActivitySnapshot,
				"",
				"q",
				"surface:weather", protocol.ActivityA2UISurface, protocol.A2UISurfaceContent{Revision: "v1", Operations: []json.RawMessage{json.RawMessage(`{"version":"1.0","createSurface":{"surfaceId":"weather","components":[{"id":"root","component":"Text","text":"三乡镇有雨"}]}}`)}},
			)
			if err != nil {
				t.Fatal(err)
			}
			f.receive(card, protocol.MustStreamFrame(protocol.EventRunFinished, "", "q", protocol.RunFinishedPayload{
				RunID: "q", Outcome: protocol.OutcomeFor(protocol.TurnCompleted), RunMetadata: protocol.RunMetadata{
					ElapsedMS: 42000,
					Usage: &protocol.UsageMeta{
						UsageTotals: protocol.UsageTotals{InputTokens: 123, OutputTokens: 45},
					},
				},
			}))
			f.snapshot(t, fmt.Sprintf("reply-card-%d", size.w))
			if phone {
				for _, name := range []string{"复制消息", "引用消息", "本轮用量", "复制我的消息", "引用我的消息"} {
					f.checkButtons(t, name, 0)
				}
				f.pane.ui.list.ScrollTo(0, ui.Start)
				f.Frame()
				f.longPressPick(t, question, "复制我的消息")
				if got := f.Clipboard(); got != question {
					t.Errorf("copied question = %q", got)
				}
				f.pane.ui.list.ScrollToEnd()
				f.Frame()
				f.longPressPick(t, "三乡镇有雨", "复制消息")
				if got := f.Clipboard(); got != first+"\n\n"+second {
					t.Errorf("copied reply = %q", got)
				}
				f.longPressPick(t, "三乡镇有雨", "引用消息")
				if f.pane.input.quote != first+"\n\n"+second || !f.Focused("消息") {
					t.Errorf("quoted reply = %q, focused = %v", f.pane.input.quote, f.Focused("消息"))
				}
				return
			}
			for _, name := range []string{"复制消息", "引用消息", "本轮用量"} {
				f.checkButtons(t, name, 1)
			}
			weather, ok := f.Find("三乡镇有雨")
			if !ok || f.bounds(t, ui.RoleButton, "复制消息").Y < weather.Y+weather.H {
				t.Errorf("expected one footer below the card, got %q", f.Texts())
			}
			f.pane.ui.list.ScrollTo(0, ui.Start)
			f.Frame()
			prompt, ok := f.Find(question)
			if !ok || prompt.H <= 0 {
				t.Fatalf("question missing: %q", f.Texts())
			}
			heading := f.bounds(t, ui.RoleStatus, "工作了 42 秒")
			if !phone {
				f.Move(prompt.X+1, prompt.Y+1)
				if after, _ := f.Find(question); after != prompt || f.bounds(t, ui.RoleStatus, "工作了 42 秒") != heading {
					t.Error("hover moved the question or heading")
				}
			}
			copyButton := f.bounds(t, ui.RoleButton, "复制我的消息")
			quote := f.bounds(t, ui.RoleButton, "引用我的消息")
			if copyButton.Y != quote.Y || copyButton.X+copyButton.W > quote.X ||
				quote.Y < prompt.Y+prompt.H || quote.X+quote.W < prompt.X+prompt.W || quote.Y+quote.H > heading.Y {
				t.Errorf("expected right-aligned actions below the question: prompt=%+v copy=%+v quote=%+v", prompt, copyButton, quote)
			}
			f.click(t, "复制我的消息")
			if got := f.Clipboard(); got != question {
				t.Errorf("copied question = %q", got)
			}
			f.pane.ui.list.ScrollToEnd()
			f.Frame()
			f.click(t, "复制消息")
			if got := f.Clipboard(); got != first+"\n\n"+second {
				t.Errorf("copied reply = %q", got)
			}
			f.click(t, "引用消息")
			if f.pane.input.quote != first+"\n\n"+second || !f.Focused("消息") {
				t.Errorf("quoted reply = %q", f.pane.input.quote)
			}
		})
	}
}

func TestFileReplyUsage(t *testing.T) {
	video := []protocol.Attachment{{Type: "file", Filename: "test.mp4", URL: "/pico/media/video"}}
	audio := []protocol.Attachment{{Type: "audio", Filename: "test.mp3", URL: "/pico/media/audio"}}
	usage := &protocol.UsageMeta{UsageTotals: protocol.UsageTotals{InputTokens: 110, OutputTokens: 27}}
	const prompt = "生成一段视频和音频"
	for _, stage := range []string{"receipt-first", "receipt-last", "history"} {
		t.Run(stage, func(t *testing.T) {
			var f *harness
			if stage == "history" {
				f = testGateway(t, protocol.SessionSummary{Key: "files", ChatID: "main", Channel: "pico"})
				f.mux.HandleFunc("GET /v1/sessions/files", func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Query().Get("include_usage") != "1" {
						t.Error("history request omitted usage")
					}
					_ = json.NewEncoder(w).
						Encode(protocol.SessionDetail{Messages: []protocol.Message{{ID: "q", Role: "user", Content: prompt, MessageMetadata: protocol.MessageMetadata{TurnID: "q"}}, {ID: "video", Role: "assistant", MessageMetadata: protocol.MessageMetadata{TurnID: "q", Attachments: video}}, {ID: "audio", Role: "assistant", MessageMetadata: protocol.MessageMetadata{TurnID: "q", Attachments: audio}}, {ID: "receipt", Role: "assistant", MessageMetadata: protocol.MessageMetadata{TurnID: "q", TurnStatus: protocol.TurnCompleted, ElapsedMS: 44000, Usage: usage}}}})
				})
				f.start(t, 760, 530, true, nil)
				f.ready(t)
			} else {
				f = newHarness(t, 760, 530, true)
				f.ready(t)
				f.receive(teststream.UserText("", "q", prompt)...)
				f.beginTurn("q")
				finish := protocol.MustStreamFrame(protocol.EventRunFinished, "", "q", protocol.RunFinishedPayload{
					RunID:       "q",
					Outcome:     protocol.OutcomeFor(protocol.TurnCompleted),
					RunMetadata: protocol.RunMetadata{ElapsedMS: 44000, Usage: usage},
				})
				if stage == "receipt-first" {
					f.receive(finish)
				}
				f.receive(teststream.Media("q", protocol.MediaEventValue{MessageID: "video", Attachments: video}),
					teststream.Media("q", protocol.MediaEventValue{MessageID: "audio", Attachments: audio}))
				if stage == "receipt-last" {
					f.receive(finish)
				}
			}
			if len(f.pane.snapshot.Messages) != 3 || !f.HasText("test.mp4") || !f.HasText("test.mp3") {
				t.Fatalf("expected only the question and both attachments: %q", f.Texts())
			}
			f.snapshot(t, "reply-files-"+stage)
			f.checkButtons(t, "复制消息", 0)
			f.checkButtons(t, "引用消息", 0)
			f.checkButtons(t, "本轮用量", 1)
			f.click(t, "本轮用量")
			f.Frame()
			if !f.HasText("110 ↑ · 27 ↓") || !f.HasText("44.0s") {
				t.Fatalf("missing usage metrics: %q", f.Texts())
			}
		})
	}
}

func TestReplyBoundariesAndSources(t *testing.T) {
	f := newHarness(t, 1280, 800, true)
	f.ready(t)
	f.receive(teststream.UserText("", "q", strings.Repeat("帮我核对一下这两份文档。", 9))...)
	f.beginTurn("q")
	f.receive(teststream.AssistantText("q", "first", "[甲](https://one.example)", true)...)
	f.receive(teststream.Thought("q", "thought", "内部过程", true)...)
	f.receive(teststream.AssistantText("q", "second", "[乙](https://two.example)", false)...)
	f.checkButtons(t, "复制消息", 0)
	f.receive(teststream.TextEnd("q", protocol.TextMessageEndPayload{MessageID: "second"}))
	f.completeTurn("q")
	f.receive(teststream.UserText("", "next", "再查一次")...)
	f.receive(teststream.AssistantText("next", "third", "下一轮。", true)...)
	f.openWork(t)
	f.checkButtons(t, "复制消息", 2)
	f.checkButtons(t, "本轮用量", 0)
	f.click(t, "来源（2）")
	if !f.HasText("one.example") || !f.HasText("two.example") {
		t.Fatal(f.Texts())
	}
	f.click(t, "复制消息")
	if got := f.Clipboard(); got != "[甲](https://one.example)\n\n[乙](https://two.example)" {
		t.Fatalf("copy crossed turn or work boundaries: %q", got)
	}
}
