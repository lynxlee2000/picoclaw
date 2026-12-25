package chat

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/app/internal/teststream"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestAnswerSources(t *testing.T) {
	supplied := []store.Source{
		{URL: "https://Docs.Example.org", Title: "官方说明", Snippet: "参考文档"},
		{URL: "file:///tmp/private"}, {URL: "javascript:alert(1)"}, {URL: "https://user:password@example.org"},
	}
	text := "[同一来源](https://docs.example.org/) 和 [**指南**](https://docs.example.org/guide)\n\n" +
		"![image](https://ignored.example/img) `[code](https://ignored.example/code)`\n\n" +
		"[文档][ref]\n\n[ref]: https://example.net/help\n\n~~~\nhttps://ignored.example\n~~~\n\n<https://example.net/more>"
	links := answerSources(text, supplied)
	if len(links) != 4 || links[0].Title != "官方说明" || links[1].Title != "指南" || links[2].Title != "文档" || links[3].URL != "https://example.net/more" {
		t.Fatalf("sources: %+v", links)
	}
}

func TestMessageParts(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h int
		dark bool
	}{{"desktop", 1280, 850, true}, {"minimum", 760, 530, false}, {"phone", 375, 812, false}} {
		t.Run(size.name, func(t *testing.T) {
			f := newHarness(t, size.w, size.h, true)
			f.ready(t)
			f.SetDark(size.dark)
			if size.w == 375 {
				f.pane.phone = true
				f.UsePointer(ui.PointerTouch, 1)
				f.SetInsets(44, 0, 34, 0)
			}
			f.receive(teststream.UserText("", "user", "帮我比较一下这两个 Go 包的适用场景")...)
			f.beginTurn("user")
			f.receive(teststream.Thought("", "think", "先核对两个包各自负责的功能，再比较它们的接口。", false)...)
			f.receive(teststream.ToolCall("", "tools", 0, "search", "web_search", `{"query":"Go net/http 和 net/url"}`, "")...)
			f.receive(teststream.ToolResult("", "result", "tools", "search", "找到两份包文档。", "", ""))
			f.receive(teststream.AssistantText("", "reply", "**发送请求**用 [net/http](https://pkg.go.dev/net/http)，**解析地址**用 [net/url](https://pkg.go.dev/net/url)。\n\n如果要先处理查询参数、再访问接口，可以把两者组合起来。", true)...)
			f.completeTurn("user")
			f.snapshot(t, "parts-"+size.name)
			heading := f.openWork(t)
			if !f.HasText("来源（2）") || !f.HasText("思考过程") || !f.HasText("web_search") || f.HasText("找到两份包文档。") {
				t.Fatalf("parts: %q", f.Texts())
			}
			f.click(t, heading)
			f.Advance(time.Second)
			f.click(t, "来源（2）")
			f.Advance(time.Second)
			f.snapshot(t, "sources-"+size.name)
			if !slices.Contains(f.Texts(), "pkg.go.dev") {
				t.Fatalf("missing reference details: %q", f.Texts())
			}
			f.click(t, "复制链接")
			if f.Clipboard() != "https://pkg.go.dev/net/http" {
				t.Fatalf("copied %q", f.Clipboard())
			}
			f.click(t, "来源（2）")
			f.Advance(time.Second)
			// On a short window the link can scroll under the pointer on
			// collapse. Its URL tooltip also contains the host name.
			if b, ok := f.AccessByRole(ui.RoleButton, "来源（2）"); !ok || b.Expanded || slices.Contains(f.Texts(), "pkg.go.dev") {
				t.Fatal("sources did not collapse")
			}
		})
	}
}

func TestToolDisclosure(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.ready(t)
	f.SetDark(true)
	const args = `{"command":"go version","working_dir":"."}`
	f.beginTurn("cmd")
	f.receive(append(
		teststream.ToolCall("", "tools", 0, "command", "exec", args, ""),
		teststream.ToolCall("", "tools", 1, "other", "read_file", `{}`, "检查项目依赖")...)...)
	if !f.HasText("检查项目依赖") {
		t.Fatal("missing tool explanation")
	}
	f.click(t, "exec")
	f.Advance(time.Second)
	f.click(t, "复制参数")
	if f.Clipboard() != args {
		t.Fatalf("expected exact input, got %q, %q", f.Clipboard(), f.Texts())
	}
	f.receive(teststream.ToolOutput("", "result", "tools", "command", "partial"))
	if !f.HasText("partial") {
		t.Fatalf("partial output: %q", f.Texts())
	}
	f.receive(teststream.ToolResult("", "final", "tools", "command", "go version go1.27.4 darwin/arm64", "done", ""))
	f.receive(teststream.ToolResult("", "r2", "tools", "other", "permission denied", "failed", ""))
	f.snapshot(t, "tool-details")
	if !f.HasText("执行失败") || f.HasText("permission denied") || f.HasText("partial") {
		t.Fatalf("incorrect state: %q", f.Texts())
	}
	f.click(t, "复制结果")
	if f.Clipboard() != "go version go1.27.4 darwin/arm64" {
		t.Fatal(f.Clipboard())
	}
	f.click(t, "exec")
	f.Advance(time.Second)
	if f.HasText("复制结果") {
		t.Fatal("tool should be collapsed")
	}
	f.click(t, "read_file")
	f.Advance(time.Second)
	if !f.HasText("permission denied") {
		t.Fatal("missing error detail")
	}
}

func TestQuoteAndCopy(t *testing.T) {
	for _, w := range []int{1160, 375} {
		f := newHarness(t, w, 780, true)
		f.ready(t)
		phone := w == 375
		if phone {
			f.pane.phone = true
			f.UsePointer(ui.PointerTouch, 1)
			f.SetInsets(44, 0, 330, 0)
		}
		const answer = "第一行**原文**\n\n第二行文字。"
		f.receive(teststream.AssistantText("", "reply", answer, true)...)
		if phone {
			f.longPressPick(t, "第二行文字。", "复制消息")
		} else {
			f.click(t, "复制消息")
		}
		if f.Clipboard() != answer {
			t.Fatalf("copy: %q", f.Clipboard())
		}
		f.click(t, "消息")
		f.Type("已有草稿")
		if phone {
			f.longPressPick(t, "第二行文字。", "引用消息")
		} else {
			f.click(t, "引用消息")
		}
		f.Frame()
		if f.pane.input.quote != answer || !f.Focused("消息") || f.pane.input.Draft().String() != "已有草稿" {
			t.Fatalf("quote/focus/draft: %q %v %q", f.pane.input.quote, f.Focused("消息"), f.pane.input.Draft())
		}
		if phone {
			f.snapshot(t, "quote-phone")
		} else {
			f.snapshot(t, "quote-desktop")
		}
		f.click(t, "移除引用")
		if f.pane.input.quote != "" || f.pane.input.Draft().String() != "已有草稿" {
			t.Fatal("remove lost draft")
		}
		if phone {
			f.longPressPick(t, "第二行文字。", "引用消息")
		} else {
			f.click(t, "引用消息")
		}
		f.Type("，继续")
		f.click(t, "发送")
		f.checkFrame(t, "> 第一行**原文**\n> \n> 第二行文字。\n\n已有草稿，继续")
		f.wait(t, func() bool {
			rows := f.pane.snapshot.Messages
			return len(rows) == 3 && rows[2].Done && rows[2].Text == "**已收到**"
		})
		f.Advance(time.Second)
		if f.pane.input.quote != "" || !f.HasText("已有草稿，继续") {
			t.Fatalf("after send: %q", f.Texts())
		}
		if phone {
			f.snapshot(t, "quote-sent-phone")
		} else {
			f.snapshot(t, "quote-sent-desktop")
		}
	}
}

func TestQuoteSelection(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.ready(t)
	f.receive(teststream.AssistantText("", "reply", "引用这里的几句话。\n\n并保留正文。", true)...)
	r, _ := f.Find("引用这里的几句话。")
	f.Press(r.X+1, r.Y+r.H/2)
	f.Move(r.X+61, r.Y+r.H/2)
	f.Release(r.X+61, r.Y+r.H/2)
	f.Frame()
	f.snapshot(t, "selection")
	copyButton := f.bounds(t, ui.RoleButton, "复制")
	quoteButton := f.bounds(t, ui.RoleButton, "引用")
	if copyButton.W <= 0 || copyButton.H <= 0 || quoteButton.H <= 0 || copyButton.X != quoteButton.X || copyButton.W != quoteButton.W || copyButton.Y+copyButton.H > quoteButton.Y {
		t.Fatalf("selection menu should have two visible aligned rows: %+v %+v", copyButton, quoteButton)
	}
	f.click(t, "复制")
	if got := f.Clipboard(); got == "" || !strings.HasPrefix("引用这里的几句话。", got) || len([]rune(got)) > 6 {
		t.Fatalf("selected copy: %q", got)
	}
	f.click(t, "引用")
	if got := f.pane.input.quote; got != f.Clipboard() {
		t.Fatalf("wrong selection %q", got)
	}
}

func TestSelectionMenuDismissesOnDeselect(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.ready(t)
	f.click(t, "消息")
	f.Type("用户消息文本")
	f.click(t, "发送")
	f.checkFrame(t, "用户消息文本")
	f.wait(t, func() bool {
		rows := f.pane.snapshot.Messages
		return len(rows) == 2 && rows[1].Done
	})
	f.receive(teststream.AssistantText("", "reply", "引用这里的几句话，并访问 [文档](https://example.org)。\n\n第二段正文内容。", true)...)
	r, ok := f.Find("引用这里的几句话，并访问 文档。")
	if !ok {
		t.Fatal("missing message paragraph")
	}
	menuOpen := func() bool {
		_, hasCopy := f.AccessByRole(ui.RoleButton, "复制")
		_, hasQuote := f.AccessByRole(ui.RoleButton, "引用")
		return hasCopy || hasQuote
	}
	selectText := func() {
		f.Press(r.X+1, r.Y+r.H/2)
		f.Move(r.X+61, r.Y+r.H/2)
		f.Release(r.X+61, r.Y+r.H/2)
		f.Frame()
		if !menuOpen() {
			t.Fatal("expected selection menu to open")
		}
	}

	// 1. Clicking empty space outside the message dismisses the menu.
	selectText()
	f.ClickAt(12, 12)
	f.Frame()
	if menuOpen() {
		t.Fatal("clicking outside the message left the selection menu open")
	}

	// 2. Clicking the composer input dismisses the menu; re-selecting works.
	selectText()
	f.click(t, "消息")
	f.Frame()
	if menuOpen() {
		t.Fatal("focusing the composer left the selection menu open")
	}

	// 3. Clicking a user message (standalone Selectable text) dismisses the menu.
	selectText()
	userRect, ok := f.Find("用户消息文本")
	if !ok {
		t.Fatal("missing user message")
	}
	f.ClickAt(userRect.X+userRect.W/2, userRect.Y+userRect.H/2)
	f.Frame()
	if menuOpen() {
		t.Fatal("clicking a user message left the selection menu open")
	}

	// 4. Clicking an interactive child inside the same Markdown body (link)
	// dismisses the menu even when focus stays within the container.
	selectText()
	link, ok := f.AccessByRole(ui.RoleLink, "文档")
	if !ok {
		t.Fatal("missing link inside markdown")
	}
	f.ClickAt(link.Bounds.X+link.Bounds.W/2, link.Bounds.Y+link.Bounds.H/2)
	f.Frame()
	if menuOpen() {
		t.Fatal("clicking a link inside markdown left the selection menu open")
	}

	// 5. Blurring the window dismisses the menu, and refocusing does not reopen it.
	selectText()
	f.SetFocused(false)
	f.Frame()
	if menuOpen() {
		t.Fatal("window blur left the selection menu open")
	}
	f.SetFocused(true)
	f.Frame()
	if menuOpen() {
		t.Fatal("window refocus reopened a dismissed selection menu")
	}

	// 6. Clicking Copy keeps the menu open; clicking outside afterwards dismisses it.
	selectText()
	f.click(t, "复制")
	if !menuOpen() {
		t.Fatal("clicking Copy closed the selection menu unexpectedly")
	}
	f.ClickAt(12, 12)
	f.Frame()
	if menuOpen() {
		t.Fatal("clicking outside after Copy left the selection menu open")
	}

	// 7. Single-clicking inside the same paragraph deselects and dismisses the menu.
	selectText()
	f.ClickAt(r.X+10, r.Y+r.H/2)
	f.Frame()
	if menuOpen() {
		t.Fatal("clicking inside the paragraph to deselect left the selection menu open")
	}

	// 8. Selecting another span in the same message reopens the menu cleanly.
	r2, ok := f.Find("第二段正文内容。")
	if !ok {
		t.Fatal("missing second paragraph")
	}
	f.Press(r2.X+1, r2.Y+r2.H/2)
	f.Move(r2.X+61, r2.Y+r2.H/2)
	f.Release(r2.X+61, r2.Y+r2.H/2)
	f.Frame()
	if !menuOpen() {
		t.Fatal("expected selection menu to open for new selection")
	}
}

func TestMessageSlotsAndQuoteDraft(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.ready(t)
	f.pane.MessageSlots = func(m store.ChatMessage, s message.Slots) message.Slots {
		if m.Kind == "assistant" {
			s.Status = func(c *ui.Context) { ui.Text(c, "自定义状态") }
		}
		return s
	}
	f.receive(teststream.AssistantText("", "reply", "需要保留的引用", true)...)
	if !f.HasText("自定义状态") {
		t.Fatal("missing slot")
	}
	f.click(t, "引用消息")
	if err := f.pane.store.NewChat("local"); err != nil {
		t.Fatal(err)
	}
	f.ready(t)
	if f.pane.input.quote != "" {
		t.Fatal("quote leaked into new chat")
	}
	if err := f.pane.store.OpenSession("local", protocol.SessionSummary{ChatID: "main", Channel: "pico"}); err != nil {
		t.Fatal(err)
	}
	f.ready(t)
	if f.pane.input.quote != "需要保留的引用" {
		t.Fatal("missing saved quote")
	}
}

func TestToolDisclosureAtEnd(t *testing.T) {
	f := newHarness(t, 375, 812, true)
	f.ready(t)
	f.pane.phone = true
	f.SetInsets(44, 0, 330, 0)
	f.UsePointer(ui.PointerTouch, 1)
	f.receive(teststream.AssistantText("", "older", strings.Repeat("上文。\n\n", 30), true)...)
	f.receive(teststream.ToolCall("", "read", 0, "call", "read_file", `{"path":"very-long-file-name-with-many-words.md"}`, "")...)
	f.receive(teststream.ToolResult("", "output", "read", "call", strings.Repeat("大段内容\n", 140), "", ""))
	f.click(t, "read_file")
	f.Advance(time.Second)
	f.snapshot(t, "tool-at-bottom")
	trigger := f.bounds(t, ui.RoleDisclosure, "read_file · 已完成")
	copyArg := f.bounds(t, ui.RoleButton, "复制参数")
	if copyArg.Y < trigger.Y+trigger.H || copyArg.Y+copyArg.H > f.bounds(t, ui.RoleTextField, "消息").Y || copyArg.H == 0 || trigger.H == 0 {
		t.Fatalf("opened out of view: trigger=%+v copy=%+v", trigger, copyArg)
	}
	f.click(t, "复制参数")
	if f.Clipboard() != `{"path":"very-long-file-name-with-many-words.md"}` {
		t.Fatal("wrong argument")
	}
}

func TestMessageSourcesAndActionsFollowStream(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.ready(t)
	f.SetLocale("en")
	f.beginTurn("sources")
	f.receive(teststream.AssistantText("", "answer", "A [source](https://example.org/", false)...)
	if f.HasText("Copy message") || f.HasText("Quote message") || f.HasText("Sources (1)") {
		t.Fatal("premature actions")
	}
	f.receive(
		teststream.TextContent("", "answer", "path)"),
		teststream.TextEnd("", protocol.TextMessageEndPayload{
			MessageID: "answer",
			TextEndMetadata: protocol.TextEndMetadata{
				Sources: &[]protocol.Source{
					{URL: "https://example.org/path", Title: "From the server", Snippet: "A short extract."},
				},
			},
		}),
	)
	f.click(t, "Sources (1)")
	f.Advance(time.Second)
	if !f.HasText("A short extract.") {
		t.Fatalf("missing supplied source: %q", f.Texts())
	}
	f.click(t, "From the server")
	if urls := f.OpenedURLs(); len(urls) != 1 || urls[0] != "https://example.org/path" {
		t.Fatalf("opened %q", urls)
	}
	f.click(t, "Copy message")
	f.Frame()
	if !f.HasText("Copied") {
		t.Fatalf("no copy feedback: %q", f.Texts())
	}
	f.Advance(2 * time.Second)
	if !f.HasText("Copy message") {
		t.Fatal("copy confirmation did not reset")
	}
	f.receive(
		teststream.ReplaceText("", "answer", "Replaced."),
		teststream.TextEnd("", protocol.TextMessageEndPayload{
			MessageID: "answer", TextEndMetadata: protocol.TextEndMetadata{Sources: &[]protocol.Source{}},
		}),
	)
	if f.HasText("Sources (1)") || f.HasText("A short extract.") {
		t.Fatal("retired sources retained")
	}
}

func TestMessageQuoteRoundTrip(t *testing.T) {
	for _, quote := range []string{"单行", "两段。\n\nSecond paragraph", "> nested\n> again", "**重点** [主页](https://example.org)"} {
		got, body := protocol.SplitQuote(protocol.Quote(quote, "追问\n下一行"))
		if got != quote || body != "追问\n下一行" {
			t.Fatalf("round trip: %q %q", got, body)
		}
	}
	if q, body := protocol.SplitQuote("> 文本\n未缩进\n\n下一段"); q != "" || body != "> 文本\n未缩进\n\n下一段" {
		t.Fatal("misread user text as a quote")
	}
	if got := quoteExcerpt("**重点** [主页](https://example.org)\n\n下一段"); got != "重点 主页 下一段" {
		t.Fatalf("quote preview: %q", got)
	}
}

func TestTurnFoldKeepsIndividualDisclosures(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.ready(t)
	f.SetDark(true)
	f.receive(teststream.UserText("", "question", "这个项目发送 HTTP 请求要装第三方库吗？")...)
	f.beginTurn("question")
	f.receive(teststream.Thought("", "before", "先查看项目依赖，再核对 Go 标准库的接口。", false)...)
	f.receive(append(append(
		teststream.ToolCall("", "batch", 0, "a", "web_search", `{"query":"Go 标准库"}`, ""),
		teststream.ToolCall("", "batch", 1, "b", "read_file", `{"path":"README.md"}`, "")...),
		teststream.ToolCall("", "batch", 2, "c", "web_fetch", `{"url":"https://pkg.go.dev/std"}`, "")...)...)
	results := map[string]string{"a": "Go 标准库索引", "b": "HTTP 客户端使用标准库 net/http。", "c": "Package http provides HTTP client and server implementations."}
	for _, id := range []string{"b", "a", "c"} {
		f.receive(teststream.ToolResult("", "r-"+id, "batch", id, results[id], "", ""))
	}
	if !f.HasText("read_file") || f.HasText("工作了 ") {
		t.Fatal("hid tool progress before answer")
	}
	f.receive(teststream.AssistantText("", "reply", "**不用安装。** 项目已经使用 [net/http](https://pkg.go.dev/net/http)。要设置超时，可以配置 `http.Client` 的 `Timeout` 字段。", true)...)
	f.completeTurn("question")
	if f.HasText("read_file") || f.HasText("思考过程") {
		t.Fatalf("activity not compacted: %q", f.Texts())
	}
	heading := f.openWork(t)
	f.click(t, "read_file")
	f.Advance(time.Second)
	if !f.HasText(results["b"]) || f.HasText(results["a"]) {
		t.Fatalf("wrong tool output: %q", f.Texts())
	}
	f.snapshot(t, "tools-group")
	f.click(t, "思考过程")
	f.Advance(time.Second)
	if !f.HasText("先查看项目依赖，再核对 Go 标准库的接口。") || f.HasText("复制思考过程") {
		t.Fatalf("unexpected reasoning panel: %q", f.Texts())
	}
	f.snapshot(t, "reasoning-group")
	f.click(t, "思考过程")
	f.Advance(time.Second)
	f.click(t, heading)
	f.Advance(time.Second)
	if f.HasText(results["b"]) {
		t.Fatal("group still visible")
	}
	f.click(t, heading)
	f.Advance(time.Second)
	if !f.HasText(results["b"]) {
		t.Fatal("individual disclosure lost on reopen")
	}
	f.click(t, heading)
	f.Advance(time.Second)
	f.click(t, "来源（1）")
	f.Advance(time.Second)
	f.click(t, "引用消息")
	f.Type("可以给个超时设置的示例吗？")
	f.Frame()
	f.snapshot(t, "reply-and-sources")
}

func TestTurnFoldByToolState(t *testing.T) {
	p := new(Pane)
	for _, state := range []string{"run", "denied", "stopped", "failed", "recorded", "skipped", "done"} {
		calls := []*store.ChatMessage{
			{ID: "one", Kind: "tool", Tag: "tool_result", ToolCard: &store.ToolCard{State: "done"}},
			{ID: "other", Kind: "tool", Tag: "tool_result", Stopped: state == "stopped", ToolCard: &store.ToolCard{State: state}},
			{ID: "two", Kind: "tool", Tag: "tool_result", ToolCard: &store.ToolCard{State: "done"}},
			{ID: "answer", Kind: "assistant", Text: "done", Done: true},
		}
		rows := p.timelineRows(store.Snapshot{Messages: calls})
		if state == "run" {
			if len(rows) != 4 || rows[0].header != nil {
				t.Fatal("collapsed an active turn")
			}
		} else if len(rows) != 2 || rows[0].header == nil || !rows[0].header.expandable || rows[1].message != calls[3] {
			t.Errorf("unexpected rows for %s: %+v", state, rows)
		}
	}
}

func TestQuoteWithAttachmentAndKeyboard(t *testing.T) {
	f := newHarness(t, 375, 812, true)
	f.ready(t)
	f.pane.phone = true
	f.UsePointer(ui.PointerTouch, 1)
	f.SetInsets(44, 0, 330, 0)
	f.receive(teststream.AssistantText("", "answer", "先核对图表，再检查单位。", true)...)
	f.longPressPick(t, "先核对图表，再检查单位。", "引用消息")
	f.Type("帮我检查这张图")
	addImage := func() {
		f.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, clipboardPNG(t)))))
		f.Command("paste")
		f.wait(t, func() bool { return len(f.pane.input.attachments) == 1 })
	}
	addImage()
	f.Advance(time.Second)
	quote := f.bounds(t, ui.RoleButton, "移除引用")
	file := f.bounds(t, ui.RoleButton, "移除 粘贴的图片.png")
	field := f.bounds(t, ui.RoleTextField, "消息")
	send := f.bounds(t, ui.RoleButton, "发送")
	f.snapshot(t, "phone-quote-attachment")
	if quote.Y+quote.H > file.Y || file.Y+file.H > field.Y || send.Y+send.H > 482 || min(quote.H, file.H, field.H, send.H) <= 0 {
		t.Fatalf("quote, file, editor, send: %+v %+v %+v %+v", quote, file, field, send)
	}
	f.click(t, "移除引用")
	if len(f.pane.input.attachments) != 1 {
		t.Fatal("removing quote discarded the image")
	}
	f.longPressPick(t, "先核对图表，再检查单位。", "引用消息")
	f.click(t, "移除 粘贴的图片.png")
	if f.pane.input.quote == "" {
		t.Fatal("removing the image discarded the quote")
	}
	f.click(t, "消息")
	addImage()
	f.click(t, "发送")
	select {
	case frame := <-f.sent:
		files := teststream.Input(frame).Attachments
		if teststream.Input(frame).Content != "> 先核对图表，再检查单位。\n\n帮我检查这张图" || len(files) != 1 {
			t.Fatalf("incomplete reply: %+v", frame.Payload)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("missing reply")
	}
	f.wait(t, func() bool {
		return !f.pane.input.sending && f.pane.input.quote == "" && len(f.pane.input.attachments) == 0
	})
}

func TestSelectionMenuTouch(t *testing.T) {
	f := newHarness(t, 375, 812, true)
	f.ready(t)
	f.SetLocale("en")
	f.SetDark(true)
	f.SetInsets(44, 0, 330, 0)
	f.receive(teststream.AssistantText("", "answer", "Select this sentence to follow up.", true)...)
	r, ok := f.Find("Select this sentence to follow up.")
	if !ok {
		t.Fatal("missing message")
	}
	selectSpan := func() {
		f.Press(r.X+1, r.Y+r.H/2)
		f.Move(r.X+80, r.Y+r.H/2)
		f.Release(r.X+80, r.Y+r.H/2)
		f.Frame()
	}
	selectSpan()
	f.snapshot(t, "selection-phone")
	copyItem := f.bounds(t, ui.RoleButton, "Copy")
	quoteItem := f.bounds(t, ui.RoleButton, "Quote")
	if copyItem.Y < 44 || quoteItem.Y+quoteItem.H > 482 || copyItem.Y+copyItem.H > quoteItem.Y || copyItem.X != quoteItem.X || copyItem.X < 0 || quoteItem.X+quoteItem.W > 375 {
		t.Fatalf("menu out of bounds: %+v, %+v", copyItem, quoteItem)
	}
	f.Key(0, ui.KeyEscape)
	f.Frame()
	if _, ok := f.AccessByRole(ui.RoleButton, "Quote"); ok {
		t.Fatal("Escape left menu open")
	}
	selectSpan()
	f.UsePointer(ui.PointerTouch, 1)
	f.click(t, "Quote")
	if f.pane.input.quote == "" || !f.Focused("Message") {
		t.Fatalf("touch quote did not reach composer: %q", f.Texts())
	}
}

func TestFloatingQuote(t *testing.T) {
	f := newHarness(t, 320, 740, true)
	f.ready(t)
	f.pane.phone, f.pane.FloatingComposer = true, true
	f.UsePointer(ui.PointerTouch, 1)
	f.SetInsets(44, 0, 300, 0)
	answer := strings.Repeat("**原文**链接 [主页](https://example.org) 继续检查第二段。\n\n", 5)
	f.receive(teststream.AssistantText("", "reply", answer, true)...)
	f.longPressPick(t, "原文链接 主页 继续检查第二段。", "引用消息")
	f.Type("继续")
	f.Advance(time.Second)
	f.snapshot(t, "inline-quote")
	remove := f.bounds(t, ui.RoleButton, "移除引用")
	field := f.bounds(t, ui.RoleTextField, "消息")
	preview, ok := f.Find(quoteExcerpt(answer))
	// Leave space for the rounded corner to the right of the close button.
	if !ok || preview.X+preview.W > remove.X || remove.X+remove.W > 320-16-8 || remove.Y+remove.H > field.Y {
		t.Fatalf("preview=%v remove=%v field=%v", preview, remove, field)
	}
	f.click(t, "发送")
	f.wait(t, func() bool { return f.pane.input.quote == "" })
	f.Advance(time.Second)
	f.snapshot(t, "inline-sent")
	sent, ok := f.Find(quoteExcerpt(answer))
	reply, found := f.Find("继续")
	if !ok || !found || sent.Y+sent.H > reply.Y || sent.X+sent.W > 320-16 {
		t.Fatalf("sent preview=%v reply=%v", sent, reply)
	}
}
