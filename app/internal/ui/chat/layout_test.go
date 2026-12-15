package chat

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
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

func TestTimelineScrollbarAtRightEdge(t *testing.T) {
	for _, size := range []struct {
		w, h      int
		hideRight bool
	}{{1760, 760, false}, {1160, 760, false}, {1160, 760, true}, {760, 530, false}, {375, 812, false}} {
		name := fmt.Sprintf("%dx%d", size.w, size.h)
		if size.hideRight {
			name += "-collapsed"
		}
		t.Run(name, func(t *testing.T) {
			f := newHarness(t, size.w, size.h, true)
			f.ready(t)
			if size.w == 375 {
				f.SetInsets(44, 0, 330, 0)
			}
			for i := range 40 {
				f.pane.store.ApplyPicoFrame(protocol.PicoFrame{
					Type: "message.create", ID: fmt.Sprint(i),
					Payload: map[string]any{"content": fmt.Sprintf("第 %d 条消息", i), "final": true},
				})
			}
			f.receive("message.create", "question", map[string]any{"role": "user", "content": "下一步呢？"})
			f.receive("message.create", "answer", map[string]any{"content": "请看这里。", "final": true})
			if size.hideRight {
				f.click(t, "收起右侧栏")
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
				f.pane.store.ApplyPicoFrame(protocol.PicoFrame{
					Type: "message.create", ID: fmt.Sprint(i),
					Payload: map[string]any{"content": fmt.Sprint(i), "final": true},
				})
			}
			add := func(id string) {
				f.receive("message.create", id, map[string]any{"content": id, "final": true})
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
			f.click(t, "回到底部")
			f.Advance(time.Second)
			checkEnd()
			add("后续消息")
			checkEnd()
		})
	}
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
			f.receive("tool_calls", "batch", map[string]any{"tool_calls": []any{
				map[string]any{"id": "one", "name": "exec", "arguments": map[string]any{"command": "go version"}},
				map[string]any{"id": "two", "name": "web_search"},
				map[string]any{"id": "three", "name": "read_file", "arguments": map[string]any{"path": "internal/very-long-directory-name/another-folder/chat/README.md"}},
			}})
			f.receive("tool_result", "second", map[string]any{"tool_call_id": "two", "content": "finished"})
			f.Advance(1050 * time.Millisecond)
			f.snapshot(t, fmt.Sprintf("tool-running-path-%d", width))
			f.receive("tool_result", "third", map[string]any{"tool_call_id": "three", "content": "permission denied", "state": "failed"})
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
	f.receive("tool_calls", "batch", map[string]any{"tool_calls": []any{map[string]any{"id": "one", "name": "exec", "arguments": map[string]any{"command": "go version"}}}})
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
