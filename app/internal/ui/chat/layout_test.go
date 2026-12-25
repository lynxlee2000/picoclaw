package chat

import (
	"fmt"
	"github.com/sipeed/picoclaw/app/internal/teststream"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (f *harness) bounds(t *testing.T, role ui.Role, name string) ui.Rect {
	t.Helper()
	item, ok := f.AccessByRole(role, name)
	if !ok {
		t.Fatalf("missing %v %q", role, name)
	}
	return item.Bounds
}

func TestTranscriptSpacing(t *testing.T) {
	for _, width := range []int{760, 375} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			f := newHarness(t, width, 812, true)
			f.ready(t)
			actionHeight := float32(24)
			if width == 375 {
				actionHeight = 28
				f.pane.phone = true
				f.UsePointer(ui.PointerTouch, 1)
				f.SetInsets(44, 0, 34, 0)
			}
			text := func(label string) ui.Rect {
				t.Helper()
				r, ok := f.Find(label)
				if !ok || r.H == 0 {
					t.Fatalf("missing %q in %q", label, f.Texts())
				}
				return r
			}
			check := func(name string, got, want float32) {
				t.Helper()
				if delta := got - want; delta < -.5 || delta > .5 {
					t.Errorf("%s = %.2f, want %.2f", name, got, want)
				}
			}
			f.receive(teststream.UserText("", "q", "核对文档")...)
			f.beginTurn("q")
			f.receive(teststream.Thought("", "t", "核对接口。", false)...)
			f.receive(teststream.ToolCall("", "r", 0, "call", "read_file", "", "")...)
			f.receive(teststream.ToolResult("", "result", "r", "call", "文件内容", "", ""))
			const answer = "结论。\n\n说明。\n\n- 第一项\n- 第二项"
			f.receive(teststream.AssistantText("", "a", answer, false)...)
			streamGap := text("说明。").Y - text("结论。").Y
			f.completeTurn("q")
			heading := f.openWork(t)
			fold := f.bounds(t, ui.RoleDisclosure, heading)
			thought := f.bounds(t, ui.RoleDisclosure, "思考过程")
			tool := f.bounds(t, ui.RoleDisclosure, "read_file · 已完成")
			body, more := text("结论。"), text("说明。")
			one, two := text("第一项"), text("第二项")
			if width == 375 {
				check("touch header including vertical padding", fold.H, 36)
				check("fold to work including divider", thought.Y-fold.Y-fold.H, 1+6)
				if _, ok := f.AccessByRole(ui.RoleButton, "复制消息"); ok {
					t.Fatal("phone transcript should not show inline message toolbar")
				}
			} else {
				check("fold to work including divider", thought.Y-fold.Y-fold.H, 8+1+6)
			}
			check("consecutive work", tool.Y-thought.Y-thought.H, 0)
			check("last work to text", body.Y-tool.Y-tool.H, 8+2)
			check("body inset", body.X-fold.X, 4)
			check("paragraph gap", more.Y-body.Y-body.H, 10)
			check("streamed paragraph position", more.Y-body.Y, streamGap)
			check("list item gap", two.Y-one.Y-one.H, 4)
			if width != 375 {
				copyButton := f.bounds(t, ui.RoleButton, "复制消息")
				check("footer gap", copyButton.Y-two.Y-two.H, 6)
				check("footer height", copyButton.H, actionHeight)
				check("footer alignment", copyButton.X, body.X)
			}

			f.click(t, "思考过程")
			f.Advance(time.Second)
			check("reasoning with tool label", text("核对接口。").X, text("read_file").X)
			f.click(t, "read_file")
			f.Advance(time.Second)
			check("tool output inside aligned panel", text("文件内容").X-text("read_file").X, 1+8)
		})
	}
}

func TestTimelineScrollbarAtRightEdge(t *testing.T) {
	for _, size := range []struct {
		w, h  int
		split bool
	}{{1760, 760, false}, {1160, 760, false}, {1160, 760, true}, {760, 530, false}, {375, 812, false}} {
		name := fmt.Sprintf("%dx%d", size.w, size.h)
		if size.split {
			name += "-split"
		}
		t.Run(name, func(t *testing.T) {
			f := newHarness(t, size.w, size.h, true)
			f.ready(t)
			if size.w == 375 {
				f.SetInsets(44, 0, 330, 0)
			}
			for i := range 40 {
				teststream.Apply(f.pane.store, teststream.AssistantText("", fmt.Sprint(i), fmt.Sprintf("第 %d 条消息", i), true)...)
			}
			f.receive(teststream.UserText("", "question", "下一步呢？")...)
			f.receive(teststream.AssistantText("", "answer", "请看这里。", true)...)
			if size.split {
				state := shell.New()
				state.RightOpen, state.RightWidth = true, 380
				slots := shell.WithChat(state, f.pane)
				slots.Right = func(c *ui.Context, _ theme.Palette, _ bool) { ui.Box(c).Fill() }
				f.Tester = ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, size.w, size.h)
				f.SetLocale("zh-Hans")
				f.Advance(time.Second)
			}
			b := f.bounds(t, ui.RoleList, "")
			if !f.pane.ui.list.AtEnd() {
				t.Fatal("timeline did not follow the last message")
			}
			right := float32(size.w)
			for _, item := range f.AccessAll() {
				if item.Role == ui.RoleSplitter && item.Bounds.X > b.X+b.W/2 {
					right = item.Bounds.X + item.Bounds.W/2
				}
			}
			user, userOK := f.Find("下一步呢？")
			reply, replyOK := f.Find("请看这里。")
			editor := f.bounds(t, ui.RoleTextField, "消息")
			f.Move(b.X+b.W/2, b.Y+b.H/2)
			f.snapshot(t, "timeline-"+name)
			if b.X+b.W < right-1 || b.X+b.W > right || b.Y+b.H > editor.Y {
				t.Errorf("timeline %+v should reach the right edge at %v and end above the composer %+v", b, right, editor)
			}
			if !userOK || !replyOK || user.X < b.X+b.W/2 || reply.X >= b.X+b.W/2 {
				t.Errorf("message alignment changed: user %+v, reply %+v", user, reply)
			}
			if reply.W <= editor.W || reply.X+reply.W/2 != editor.X+editor.W/2 {
				t.Errorf("reply %+v and editor %+v are no longer aligned", reply, editor)
			}
			// Drag at the pane edge, outside the centered message column.
			x, y := right-6, b.Y+b.H-12
			f.Move(x, y)
			f.Press(x, y)
			f.Move(x, b.Y+12)
			f.Release(x, b.Y+12)
			f.Advance(time.Second)
			if first, _ := f.pane.ui.list.Visible(); first != 0 {
				t.Errorf("after dragging the right thumb to the top, first visible row = %d", first)
			}
			if size.w == 375 {
				// Start beside the floating button.
				f.FingerDown(b.W/4, b.Y+b.H-30)
				f.FingerMove(b.W/4, b.Y+b.H-48)
				f.Advance(16 * time.Millisecond)
				f.FingerMove(b.W/4, b.Y+30)
				f.FingerUp(b.W/4, b.Y+30)
				f.Advance(time.Second)
				if first, _ := f.pane.ui.list.Visible(); first == 0 {
					t.Error("finger swipe did not scroll the conversation")
				}
			}
		})
	}
}

func TestScrollToBottom(t *testing.T) {
	for _, width := range []int{760, 375} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			height := 530
			if width == 375 {
				height = 812
			}
			f := newHarness(t, width, height, true)
			f.ready(t)
			if width == 375 {
				f.SetInsets(44, 0, 330, 0)
			}
			for i := range 40 {
				teststream.Apply(f.pane.store, teststream.AssistantText("", fmt.Sprint(i), fmt.Sprint(i), true)...)
			}
			add := func(id string) {
				f.receive(teststream.AssistantText("", id, id, true)...)
			}
			checkEnd := func() {
				t.Helper()
				if _, ok := f.AccessByRole(ui.RoleButton, "回到底部"); ok || !f.pane.ui.list.AtEnd() {
					t.Fatal("expected latest message with scroll button hidden")
				}
			}
			add("初始消息")
			checkEnd()
			list := f.bounds(t, ui.RoleList, "")
			f.Scroll(list.X+list.W/2, list.Y+list.H/2, 0, -1000)
			f.Advance(time.Second)
			add("阅读历史时收到的消息")
			btn := f.bounds(t, ui.RoleButton, "回到底部")
			if btn.X+btn.W/2 != list.X+list.W/2 || btn.Y < list.Y+list.H/2 || btn.Y+btn.H > list.Y+list.H {
				t.Fatalf("button %+v outside bottom center of %+v", btn, list)
			}
			if width == 375 {
				f.UsePointer(ui.PointerTouch, 1)
			}
			startY := f.pane.ui.scroll.Y
			f.click(t, "回到底部")
			if f.pane.ui.list.AtEnd() {
				t.Fatal("scroll-to-bottom jumped immediately instead of gliding")
			}
			if !f.FramePending() {
				t.Fatal("scroll-to-bottom scheduled no animation frame")
			}
			f.Advance(100 * time.Millisecond)
			midY := f.pane.ui.scroll.Y
			if midY <= startY || f.pane.ui.list.AtEnd() {
				t.Fatalf("mid-glide at 100ms: y=%v (start=%v, max=%v), atEnd=%v", midY, startY, f.pane.ui.scroll.MaxY, f.pane.ui.list.AtEnd())
			}
			f.Advance(time.Second)
			checkEnd()
			if f.FramePending() {
				t.Fatal("scroll-to-bottom did not settle")
			}
			add("后续消息")
			checkEnd()
		})
	}
}

func TestScrollToBottomInterruptedAndDynamic(t *testing.T) {
	t.Run("user-scroll-cancels", func(t *testing.T) {
		f := newHarness(t, 760, 530, true)
		f.ready(t)
		for i := range 60 {
			teststream.Apply(f.pane.store, teststream.AssistantText("", fmt.Sprint(i), fmt.Sprintf("消息 %d", i), true)...)
		}
		f.receive(teststream.AssistantText("", "end", "最后一条", true)...)
		list := f.bounds(t, ui.RoleList, "")
		cx, cy := list.X+list.W/2, list.Y+list.H/2
		f.Scroll(cx, cy, 0, -2000)
		f.Advance(time.Second)

		// Wheel up cancels mid-glide and re-shows the button.
		f.click(t, "回到底部")
		f.Advance(80 * time.Millisecond)
		f.Move(cx, cy)
		f.Wheel(cx, cy, 0, -120)
		f.Advance(time.Second)
		if f.pane.ui.list.AtEnd() || f.pane.ui.bottomScroll.active {
			t.Fatalf("wheel up did not cancel glide: atEnd=%v active=%v", f.pane.ui.list.AtEnd(), f.pane.ui.bottomScroll.active)
		}
		if _, ok := f.AccessByRole(ui.RoleButton, "回到底部"); !ok {
			t.Fatal("scroll-to-bottom button did not reappear after wheel cancel")
		}

		// Touchpad scroll up cancels mid-glide too.
		f.click(t, "回到底部")
		f.Advance(80 * time.Millisecond)
		f.Scroll(cx, cy, 0, -150)
		f.Advance(time.Second)
		if f.pane.ui.list.AtEnd() || f.pane.ui.bottomScroll.active {
			t.Fatalf("touchpad scroll did not cancel glide: atEnd=%v active=%v", f.pane.ui.list.AtEnd(), f.pane.ui.bottomScroll.active)
		}
		if f.FramePending() {
			t.Fatal("cancelled glide did not settle")
		}
	})

	t.Run("touch-drag-cancels", func(t *testing.T) {
		f := newHarness(t, 375, 812, true)
		f.ready(t)
		f.SetInsets(44, 0, 330, 0)
		for i := range 60 {
			teststream.Apply(f.pane.store, teststream.AssistantText("", fmt.Sprint(i), fmt.Sprintf("消息 %d", i), true)...)
		}
		f.receive(teststream.AssistantText("", "end", "最后一条", true)...)
		list := f.bounds(t, ui.RoleList, "")
		f.Scroll(list.X+list.W/2, list.Y+list.H/2, 0, -2000)
		f.Advance(time.Second)

		f.UsePointer(ui.PointerTouch, 1)
		f.click(t, "回到底部")
		f.Advance(80 * time.Millisecond)
		f.FingerDown(list.X+list.W/4, list.Y+80)
		f.FingerMove(list.X+list.W/4, list.Y+100)
		f.Advance(16 * time.Millisecond)
		f.FingerMove(list.X+list.W/4, list.Y+240)
		f.FingerUp(list.X+list.W/4, list.Y+240)
		f.Advance(time.Second)
		if f.pane.ui.list.AtEnd() || f.pane.ui.bottomScroll.active {
			t.Fatalf("touch drag did not cancel glide: atEnd=%v active=%v", f.pane.ui.list.AtEnd(), f.pane.ui.bottomScroll.active)
		}
		if _, ok := f.AccessByRole(ui.RoleButton, "回到底部"); !ok {
			t.Fatal("scroll-to-bottom button did not reappear after touch cancel")
		}
	})

	t.Run("variable-heights-and-new-message-mid-glide", func(t *testing.T) {
		f := newHarness(t, 760, 530, true)
		f.ready(t)
		tall := strings.Repeat("这是一段较长的多行回复内容，用来制造显著不同的消息行高。\n\n", 8)
		for i := range 70 {
			body := fmt.Sprintf("短消息 %d", i)
			if i >= 15 && i <= 50 {
				body = fmt.Sprintf("长消息 %d\n\n%s", i, tall)
			}
			teststream.Apply(f.pane.store, teststream.AssistantText("", fmt.Sprint(i), body, true)...)
		}
		f.receive(teststream.AssistantText("", "tail", "末尾消息", true)...)
		// Drag scrollbar thumb straight to top so middle tall rows remain unmeasured.
		list := f.bounds(t, ui.RoleList, "")
		x, y := list.X+list.W-6, list.Y+list.H-12
		f.Move(x, y)
		f.Press(x, y)
		f.Move(x, list.Y+12)
		f.Release(x, list.Y+12)
		f.Advance(time.Second)
		if first, _ := f.pane.ui.list.Visible(); first != 0 {
			t.Fatalf("expected top row 0, got %d", first)
		}

		f.click(t, "回到底部")
		prevFirst, _ := f.pane.ui.list.Visible()
		for step := range 10 {
			f.Advance(32 * time.Millisecond)
			if step == 4 {
				f.receive(teststream.AssistantText("", "late", "滚动途中到达的新消息", true)...)
			}
			first, _ := f.pane.ui.list.Visible()
			if first < prevFirst {
				t.Fatalf("step %d jumped backward from row %d to row %d", step, prevFirst, first)
			}
			prevFirst = first
		}
		f.Advance(time.Second)
		if !f.pane.ui.list.AtEnd() || f.FramePending() {
			t.Fatalf("did not land cleanly at end: atEnd=%v pending=%v", f.pane.ui.list.AtEnd(), f.FramePending())
		}
		if !f.HasText("滚动途中到达的新消息") {
			t.Fatal("newly arrived message not visible at bottom")
		}
	})

	t.Run("takes-over-from-active-wheel-glide", func(t *testing.T) {
		f := newHarness(t, 760, 530, true)
		f.ready(t)
		for i := range 60 {
			teststream.Apply(f.pane.store, teststream.AssistantText("", fmt.Sprint(i), fmt.Sprintf("消息 %d", i), true)...)
		}
		f.receive(teststream.AssistantText("", "end", "最后一条", true)...)
		list := f.bounds(t, ui.RoleList, "")
		cx, cy := list.X+list.W/2, list.Y+list.H/2
		f.Move(cx, cy)
		f.Wheel(cx, cy, 0, -600)
		// Advance only partway through the wheel's 150ms glide, then click the button.
		f.Advance(48 * time.Millisecond)
		f.click(t, "回到底部")
		f.Advance(time.Second)
		if !f.pane.ui.list.AtEnd() || f.FramePending() {
			t.Fatalf("did not override active wheel glide: atEnd=%v pending=%v", f.pane.ui.list.AtEnd(), f.FramePending())
		}
	})

	t.Run("reduce-motion-jumps-immediately", func(t *testing.T) {
		f := newHarness(t, 760, 530, true)
		f.ready(t)
		f.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
		for i := range 40 {
			teststream.Apply(f.pane.store, teststream.AssistantText("", fmt.Sprint(i), fmt.Sprint(i), true)...)
		}
		f.receive(teststream.AssistantText("", "end", "最后一条", true)...)
		list := f.bounds(t, ui.RoleList, "")
		f.Scroll(list.X+list.W/2, list.Y+list.H/2, 0, -1000)
		f.Advance(time.Second)

		f.click(t, "回到底部")
		f.Frame()
		if !f.pane.ui.list.AtEnd() || f.pane.ui.bottomScroll.active {
			t.Fatalf("ReduceMotion did not jump immediately: atEnd=%v active=%v", f.pane.ui.list.AtEnd(), f.pane.ui.bottomScroll.active)
		}
	})
}

func TestRecentChatNavigation(t *testing.T) {
	f := testGateway(t,
		protocol.SessionSummary{Key: "with-thought", Channel: "pico", ChatID: "trip", Title: "旅行计划"},
		protocol.SessionSummary{Key: "with-upload", Channel: "pico", ChatID: "notes", Title: "会议记录"},
	)
	f.start(t, 1160, 760, true, nil)
	f.ready(t)
	f.wait(t, func() bool { return f.HasText("会议记录") })
	row := func(name string) ui.Rect { return f.bounds(t, ui.RoleTreeItem, name) }
	main, a, b := row("主会话"), row("旅行计划"), row("会议记录")
	x := int(a.X + 5)
	ay, by := int(a.Y+a.H/2), int(b.Y+b.H/2)
	mid := (ay + by) / 2
	base := f.Image()
	f.Move(float32(x), float32(ay))
	f.Advance(250 * time.Millisecond)
	hover := f.Image().RGBAAt(x, ay)
	f.snapshot(t, "sidebar-hover")
	if hover == base.RGBAAt(x, ay) {
		t.Error("hovered recent chat has no highlight")
	}
	f.Move(float32(x), float32(by))
	f.Advance(70 * time.Millisecond)
	f.snapshot(t, "sidebar-moving")
	if f.Image().RGBAAt(x, mid) == base.RGBAAt(x, mid) || f.pane.current.chat != store.MainChatID {
		t.Error("hover should glide across the gap and leave the selection alone")
	}
	f.Advance(250 * time.Millisecond)
	if img := f.Image(); img.RGBAAt(x, ay) != base.RGBAAt(x, ay) || img.RGBAAt(x, by) != hover {
		t.Error("hover did not move to the next recent chat")
	}
	f.click(t, "会议记录")
	f.ready(t)
	f.Move(1, 1)
	f.Advance(time.Second)
	f.snapshot(t, "sidebar-selected")
	if f.pane.current.chat != "notes" || row("会议记录") != b || row("主会话") != main {
		t.Fatal("selection changed the layout or opened the wrong conversation")
	}
	selected := f.Image()
	if selected.RGBAAt(int(b.X), by) == base.RGBAAt(int(b.X), by) {
		t.Error("selected chat has no persistent border")
	}
	// Opening a chat focuses its editor. Focus the sidebar without switching chats.
	f.click(t, "会议记录")
	if f.Image().RGBAAt(x, by) != selected.RGBAAt(x, by) {
		t.Error("focus changed the selected chat's fill")
	}
	f.Key(0, ui.KeyUp)
	f.ready(t)
	if f.pane.current.chat != "trip" {
		t.Fatal("arrow key did not switch to the previous chat")
	}
}

func TestRecentChatHoverAfterScroll(t *testing.T) {
	sessions := make([]protocol.SessionSummary, 36)
	for i := range sessions {
		id := fmt.Sprint(i)
		sessions[i] = protocol.SessionSummary{Key: id, Channel: "pico", ChatID: id, Title: "会话 " + id}
	}
	f := testGateway(t, sessions...)
	f.start(t, 1160, 760, true, nil)
	f.SetDark(true)
	f.SetPreferences(ui.Preferences{ReduceMotion: true})
	f.ready(t)
	f.wait(t, func() bool { return f.HasText(sessions[0].Title) })
	tree := f.bounds(t, ui.RoleTree, "")
	first := f.bounds(t, ui.RoleTreeItem, sessions[0].Title)
	create := f.bounds(t, ui.RoleButton, "新建会话")
	if first.X != create.X || first.W != create.W || first.X+first.W >= tree.X+tree.W {
		t.Fatalf("sidebar has no scrollbar gutter or rows are misaligned: tree %+v, row %+v, button %+v",
			tree, first, create)
	}
	x, y := first.X+5, first.Y+first.H/2
	rest := f.Image().RGBAAt(int(x), int(y))
	f.Move(x, y)
	f.Advance(250 * time.Millisecond)
	hover := f.Image().RGBAAt(int(x), int(y))
	// Scroll by whole rows under a stationary pointer.
	next := f.bounds(t, ui.RoleTreeItem, sessions[1].Title)
	f.Scroll(x, y, 0, 12*(next.Y-first.Y))
	f.Advance(250 * time.Millisecond)
	f.snapshot(t, "sidebar-scrolled")
	under := f.bounds(t, ui.RoleTreeItem, sessions[12].Title)
	if y < under.Y || y >= under.Y+under.H || hover == rest || f.Image().RGBAAt(int(x), int(y)) != hover {
		t.Fatalf("highlight lost the row under the pointer after scrolling: y=%v, row %+v", y, under)
	}
	f.Move(1, 1)
	f.Advance(250 * time.Millisecond)
	if f.Image().RGBAAt(int(x), int(y)) != rest {
		t.Error("hover remained after leaving the sidebar")
	}
}

func TestToolControlsFollowSummary(t *testing.T) {
	for _, width := range []int{1440, 760, 375} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			f := newHarness(t, width, 720, true)
			f.ready(t)
			if width == 375 {
				f.UsePointer(ui.PointerTouch, 1)
				f.SetInsets(44, 0, 34, 0)
			}
			f.SetDark(width == 1440)
			f.receive(append(append(
				teststream.ToolCall("", "batch", 0, "one", "exec", `{"command":"go version"}`, ""),
				teststream.ToolCall("", "batch", 1, "two", "web_search", "", "")...),
				teststream.ToolCall("", "batch", 2, "three", "read_file", `{"path":"internal/very-long-directory-name/another-folder/chat/README.md"}`, "")...)...)
			f.receive(teststream.ToolResult("", "second", "batch", "two", "finished", "", ""))
			f.Advance(1050 * time.Millisecond)
			f.snapshot(t, fmt.Sprintf("tool-running-path-%d", width))
			f.receive(teststream.ToolResult("", "third", "batch", "three", "permission denied", "failed", ""))
			f.snapshot(t, fmt.Sprintf("tool-inline-%d", width))
			running := f.bounds(t, ui.RoleDisclosure, "exec · 执行中")
			done := f.bounds(t, ui.RoleDisclosure, "web_search · 已完成")
			failed := f.bounds(t, ui.RoleDisclosure, "read_file · 执行失败")
			_, hasStatus := f.Find("执行中")
			summary, _ := f.Find("go version")
			name, _ := f.Find("web_search")
			failure, _ := f.Find("执行失败")
			if tail := running.X + running.W - summary.X - summary.W; hasStatus || tail < 12 || tail > 40 {
				t.Fatalf("unexpected running controls: %+v %+v status=%t", running, summary, hasStatus)
			}
			if tail := done.X + done.W - name.X - name.W; tail < 30 || tail > 60 {
				t.Fatalf("controls detached from tool without a summary: %+v %+v", done, name)
			}
			if failed.X+failed.W > float32(width) || failure.W <= 0 || failure.X+failure.W+16 > failed.X+failed.W {
				t.Fatalf("long path clipped status or chevron: %+v %+v", failed, failure)
			}
			f.ClickAt(done.X+done.W-12, done.Y+done.H/2)
			f.Advance(time.Second)
			if !f.HasText("finished") {
				t.Fatal("inline chevron did not expand tool output")
			}
			f.Key(0, ui.KeySpace)
			f.Advance(time.Second)
			if f.HasText("finished") {
				t.Fatal("space did not collapse focused tool")
			}
		})
	}
}

func TestToolSweepMovesWithoutChangingLayout(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.ready(t)
	f.receive(teststream.ToolCall("", "batch", 0, "one", "exec", `{"command":"go version"}`, "")...)
	f.Advance(400 * time.Millisecond)
	bounds := f.bounds(t, ui.RoleDisclosure, "exec · 执行中")
	before := f.Image()
	f.Advance(600 * time.Millisecond)
	if f.bounds(t, ui.RoleDisclosure, "exec · 执行中") != bounds {
		t.Fatal("sweep shifted the tool row")
	}
	after := f.Image()
	for _, text := range []string{"exec", "go version"} {
		rect, ok := f.Find(text)
		if !ok {
			t.Fatalf("missing %q", text)
		}
		changed := false
		for y := int(rect.Y); y < int(rect.Y+rect.H) && !changed; y++ {
			for x := int(rect.X); x < int(rect.X+rect.W); x++ {
				if before.At(x, y) != after.At(x, y) {
					changed = true
					break
				}
			}
		}
		if !changed {
			t.Errorf("%q did not animate", text)
		}
	}
}

func TestFloatingComposerScroll(t *testing.T) {
	f := newHarness(t, 390, 844, true)
	f.ready(t)
	f.pane.FloatingComposer = true
	state := shell.New()
	state.UseNativeNavigation(func() {})
	slots := shell.WithChat(state, f.pane)
	f.Tester = ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 390, 844)
	f.SetLocale("zh-Hans")
	f.SetInsets(55, 0, 90, 0)
	for i := range 18 {
		teststream.Apply(f.pane.store, teststream.AssistantText("", fmt.Sprint(i), fmt.Sprint(i), true)...)
	}
	f.receive(teststream.AssistantText("", "end", "最后一条消息", true)...)
	f.Frame()
	checkEnd := func() {
		t.Helper()
		f.Frame()
		end, ok := f.Find("最后一条消息")
		input := f.bounds(t, ui.RoleTextField, "消息")
		if !ok || end.Y+end.H > input.Y || !f.pane.ui.list.AtEnd() {
			t.Fatalf("end=%+v input=%+v atEnd=%v", end, input, f.pane.ui.list.AtEnd())
		}
	}
	checkEnd()
	list := f.bounds(t, ui.RoleList, "")
	input := f.bounds(t, ui.RoleTextField, "消息")
	if list.Y > 1 || list.Y+list.H < input.Y+input.H {
		t.Fatalf("viewport %+v does not extend behind input %+v", list, input)
	}
	f.Scroll(200, 340, 0, -320)
	f.Advance(time.Second)
	if f.pane.ui.list.AtEnd() || input != f.bounds(t, ui.RoleTextField, "消息") {
		t.Fatal("scroll should move history alone")
	}
	f.click(t, "回到底部")
	f.Advance(time.Second)
	checkEnd()
	// The root gets the final safe area first. UIKit then presents the
	// intermediate positions, independently of the Go animation clock.
	f.pane.KeyboardEdge = 140
	f.SetInsets(55, 0, 330, 0)
	f.Frame()
	if got := f.bounds(t, ui.RoleTextField, "消息"); got != input {
		t.Fatalf("jump before keyboard moved: %v -> %v", input, got)
	}
	f.pane.KeyboardEdge = 225
	f.Frame()
	mid := f.bounds(t, ui.RoleTextField, "消息")
	f.pane.KeyboardEdge = 330
	checkEnd()
	up := f.bounds(t, ui.RoleTextField, "消息")
	if !(up.Y < mid.Y && mid.Y < input.Y) {
		t.Fatalf("opening keyboard: %v -> %v -> %v", input, mid, up)
	}
	f.SetInsets(55, 0, 90, 0)
	f.pane.KeyboardEdge = 215
	f.Frame()
	mid = f.bounds(t, ui.RoleTextField, "消息")
	f.pane.KeyboardEdge = 140
	checkEnd()
	if !(up.Y < mid.Y && mid.Y < input.Y) || input != f.bounds(t, ui.RoleTextField, "消息") {
		t.Fatalf("closing keyboard: %v -> %v -> %v", up, mid, f.bounds(t, ui.RoleTextField, "消息"))
	}
}
