package chat

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/app/internal/teststream"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/genui"
)

func (f *harness) openWork(t *testing.T) string {
	t.Helper()
	for _, a := range f.AccessAll() {
		if a.Role == ui.RoleDisclosure && (strings.HasPrefix(a.Name, "工作了 ") || a.Name == "已工作") {
			if a.Expanded {
				t.Fatalf("turn already open: %q", a.Name)
			}
			f.click(t, a.Name)
			f.Advance(time.Second)
			if opened, ok := f.AccessByRole(ui.RoleDisclosure, a.Name); !ok || !opened.Expanded {
				t.Fatalf("could not expand %q: %q", a.Name, f.Texts())
			}
			return a.Name
		}
	}
	t.Fatalf("no work disclosure: %q", f.Texts())
	return ""
}

func TestWorkDuration(t *testing.T) {
	for _, tc := range []struct {
		ms     int64
		en, zh string
	}{
		{35, "35ms", "35 毫秒"},
		{1000, "1s", "1 秒"},
		{3550, "3.6s", "3.6 秒"},
		{9999, "10s", "10 秒"},
		{10499, "10s", "10 秒"},
		{59500, "1m 0s", "1 分 0 秒"},
		{83000, "1m 23s", "1 分 23 秒"},
		{3599999, "1h", "1 小时"},
		{3601000, "1h 1s", "1 小时 1 秒"},
		{3725000, "1h 2m 5s", "1 小时 2 分 5 秒"},
	} {
		for locale, want := range map[string]string{"en": tc.en, "zh-Hans": tc.zh} {
			if got := workDuration(tc.ms, locales.In(locale)); got != want {
				t.Errorf("%s %dms: %q, want %q", locale, tc.ms, got, want)
			}
		}
	}
}

func TestWorkingClockFollowsViewTimeAndStops(t *testing.T) {
	var since time.Time
	var frames int
	tt := ui.NewTester(func(c *ui.Context) {
		frames++
		if !since.IsZero() {
			workingStatus(c, since, locales.In("en"))
		}
	}, 375, 90)
	since = tt.Now().Add(-58750 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("Working for 58s") {
		t.Fatalf("missing initial elapsed time: %q", tt.Texts())
	}
	tt.Advance(250 * time.Millisecond)
	if !tt.HasText("Working for 59s") {
		t.Fatalf("timer drifted past next second: %q", tt.Texts())
	}
	tt.Advance(time.Second)
	if !tt.HasText("Working for 1m 0s") {
		t.Fatalf("missing minute rollover: %q", tt.Texts())
	}
	since = time.Time{}
	tt.Frame()
	tt.Advance(time.Second)
	settled := frames
	tt.Advance(time.Minute)
	if tt.FramePending() || frames != settled {
		t.Fatalf("hidden timer still scheduling frames: %d -> %d", settled, frames)
	}
}

func TestReplyLoadingUntilFirstContent(t *testing.T) {
	for _, phone := range []bool{false, true} {
		t.Run(fmt.Sprintf("phone=%t", phone), func(t *testing.T) {
			f := testGateway(t)
			// Hold the socket's automatic response until the test reads the input.
			f.sent = make(chan protocol.StreamFrame)
			if phone {
				f.startOn(t, 375, 812, true, true, nil)
				f.UsePointer(ui.PointerTouch, 1)
				f.SetInsets(44, 0, 330, 0)
				f.SetDark(true)
			} else {
				f.start(t, 760, 530, true, nil)
			}
			f.ready(t)
			f.click(t, "消息")
			f.Type("查看文档")
			if phone {
				f.click(t, "发送")
			} else {
				f.Key(0, ui.KeyEnter)
			}
			f.wait(t, func() bool { return len(f.pane.snapshot.Messages) == 1 })
			defer f.checkFrame(t, "查看文档")
			id := f.pane.snapshot.Messages[0].ID
			dots := func() ui.Rect { return f.bounds(t, ui.RoleProgress, "等待回复…") }
			dots()
			f.receive(teststream.InputAck(id, ""))
			dots()
			f.beginTurn(id)
			r := dots()
			editor := f.bounds(t, ui.RoleTextField, "消息")
			if !f.HasText("已工作 ") || r.W <= 0 || r.H <= 0 || r.Y+r.H > editor.Y {
				t.Fatalf("waiting dots outside reply area: %+v editor=%+v %q", r, editor, f.Texts())
			}
			f.snapshot(t, fmt.Sprintf("reply-loading-%t", phone))
			before := f.Image()
			f.Advance(300 * time.Millisecond)
			after := f.Image()
			changed := false
			for y := int(r.Y); y < int(r.Y+r.H) && !changed; y++ {
				for x := int(r.X); x < int(r.X+r.W); x++ {
					if before.At(x, y) != after.At(x, y) {
						changed = true
						break
					}
				}
			}
			if !changed || dots() != r {
				t.Fatal("dots should animate without moving the reply")
			}
			f.receive(teststream.Thought(id, "step", "核对文档", true)...)
			dots()
			f.receive(teststream.ToolCall(id, "tool", 0, "call", "read_file", "", "")...)
			dots()
			f.receive(teststream.ToolResult(id, "result", "tool", "call", "ok", "", ""))
			tool := f.bounds(t, ui.RoleDisclosure, "read_file · 已完成")
			if dots().Y < tool.Y+tool.H {
				t.Fatal("waiting dots should follow the last tool")
			}
			f.snapshot(t, fmt.Sprintf("reply-after-tool-%t", phone))
			f.receive(teststream.AssistantText(id, "reply", "  \n", false)...)
			dots()
			f.receive(teststream.TextContent(id, "reply", "第一段"))
			if _, ok := f.AccessByRole(ui.RoleProgress, "等待回复…"); ok || !f.HasText("第一段") || !f.HasText("已工作 ") {
				t.Fatalf("first visible content should replace only the dots: %q", f.Texts())
			}
		})
	}
}

func TestReplyLoadingFollowsActiveTurn(t *testing.T) {
	p := new(Pane)
	s := store.Snapshot{
		CurrentTurnID: "q", Typing: true, Turns: map[string]store.Turn{"q": {Status: protocol.TurnRunning}},
		Messages: []*store.ChatMessage{
			{ID: "q", TurnID: "q", Kind: "user"},
			{ID: "next", TurnID: "next", Kind: "user", Queued: true},
			{ID: "feedback", TurnID: "q", Kind: "assistant", Tag: "tool_feedback", Text: "Checking…"},
		},
	}
	rows := p.timelineRows(s)
	if len(rows) != 4 || !rows[2].waiting || rows[3].waiting {
		t.Fatalf("dots should follow the tool feedback, before the queued prompt: %+v", rows)
	}
	s.Messages = append(s.Messages, &store.ChatMessage{
		ID: "audio", TurnID: "q", Kind: "voice", Media: []protocol.Attachment{{Type: "audio"}},
	})
	for _, row := range p.timelineRows(s) {
		if row.waiting {
			t.Fatal("an audio reply should replace the dots without text")
		}
	}
}

func TestReplyLoadingEndsWithoutContent(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.ready(t)
	for _, status := range []protocol.TurnStatus{protocol.TurnCompleted, protocol.TurnStopped, protocol.TurnFailed} {
		id := string(status)
		f.beginTurn(id) // A replay can start before its prompt arrives.
		f.bounds(t, ui.RoleProgress, "等待回复…")
		f.receive(teststream.RunFinished(id, status, 1200))
		if _, ok := f.AccessByRole(ui.RoleProgress, "等待回复…"); ok {
			t.Fatalf("dots still visible after %s", status)
		}
	}
}

func TestFailedToolFoldsOnlyAfterTurnEnds(t *testing.T) {
	for _, width := range []int{760, 375} {
		f := newHarness(t, width, 530, true)
		if width == 375 {
			f.pane.phone = true
			f.UsePointer(ui.PointerTouch, 1)
		}
		f.ready(t)
		f.beginTurn("q")
		f.receive(teststream.ToolCall("q", "tools", 0, "call", "exec", "", "")...)
		f.receive(teststream.ToolResult("q", "result", "tools", "call", "permission denied", "failed", ""))
		if !f.HasText("exec · 执行失败") {
			t.Fatalf("failure hidden during work: %q", f.Texts())
		}
		f.receive(teststream.RunFinished("q", protocol.TurnCompleted, 1200))
		if f.HasText("exec") {
			t.Fatalf("failed step outside completed work: %q", f.Texts())
		}
		f.openWork(t)
		f.click(t, "exec")
		f.Advance(time.Second)
		if !f.HasText("permission denied") {
			t.Fatalf("missing error details: %q", f.Texts())
		}
	}
}

func TestUnscopedNoticeAfterReplyStaysVisible(t *testing.T) {
	for _, kind := range []string{"approval", "approval_notice", "failover"} {
		reply := &store.ChatMessage{ID: "reply", Kind: "assistant", Done: true}
		notice := &store.ChatMessage{ID: "notice", Kind: kind, Done: true}
		rows := new(Pane).timelineRows(store.Snapshot{Messages: []*store.ChatMessage{reply, notice}})
		if len(rows) != 2 || rows[0].message != reply || rows[1].message != notice {
			t.Errorf("%s folded into unrelated reply: %+v", kind, rows)
		}
	}
}

func TestApprovalWorkSpacing(t *testing.T) {
	rows := []timelineRow{
		{message: &store.ChatMessage{Kind: "tool"}},
		{message: &store.ChatMessage{Kind: "approval"}},
		{message: &store.ChatMessage{Kind: "thought"}},
	}
	for i := 0; i < 2; i++ {
		if gap := timelineGap(&ui.Theme{Spacing: 4}, rows, i); gap != 0 {
			t.Errorf("unexpected gap after %s: %v", rows[i].message.Kind, gap)
		}
	}
}

func TestLateApprovalFoldsWithOriginalTurn(t *testing.T) {
	for _, width := range []int{760, 375} {
		f := newHarness(t, width, 530, true)
		if width == 375 {
			f.pane.phone = true
			f.UsePointer(ui.PointerTouch, 1)
		}
		f.ready(t)
		f.beginTurn("q")
		f.receive(teststream.RunFinished("q", protocol.TurnCompleted, 1200))
		f.receive(teststream.Approval("q", "old", protocol.ApprovalActivityContent{
			Token: "old", Command: "echo old", ExpiresAt: protocol.EventTime{Time: time.Now().Add(-time.Minute)},
		}))
		if f.HasText("审批已过期") {
			t.Fatalf("late approval outside work: %q", f.Texts())
		}
		f.openWork(t)
		if !f.HasText("审批已过期") {
			t.Fatalf("missing late approval: %q", f.Texts())
		}
	}
}

func TestTurnFoldDeliveryOrder(t *testing.T) {
	for _, stopFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("stop-first=%t", stopFirst), func(t *testing.T) {
			f := newHarness(t, 760, 530, true)
			f.ready(t)
			f.SetLocale("en")
			f.receive(teststream.UserText("", "prompt", "Look up the docs")...)
			f.beginTurn("prompt")
			f.receive(teststream.Thought("", "reason", "Looking up the reference.", false)...)
			f.receive(teststream.AssistantText("prompt", "intro", "I will check the docs.", false)...)
			f.receive(teststream.ToolCall("", "intro", 0, "call", "web_search", "", "")...)
			f.receive(teststream.ToolResult("", "result", "intro", "call", "result", "", ""))
			if !f.HasText("I will check the docs.") || !f.HasText("Working for ") || !f.HasText("web_search") ||
				f.HasText("Worked for ") {
				t.Fatalf("expected live activity: %q", f.Texts())
			}
			if stopFirst {
				f.completeTurn("prompt")
			}
			f.receive(
				teststream.TextStart("prompt", protocol.TextMessageStartPayload{MessageID: "reply", Role: "assistant"}),
				teststream.TextContent("prompt", "reply", "See the manual."),
				teststream.TextEnd("prompt", protocol.TextMessageEndPayload{
					MessageID: "reply",
					TextEndMetadata: protocol.TextEndMetadata{
						Usage: &protocol.UsageMeta{ElapsedMS: 83000, DurationMS: 1000},
					},
				}),
			)
			if !stopFirst {
				if !f.HasText("web_search") || !f.HasText("Working for ") || f.HasText("Worked for ") {
					t.Fatalf("folded before the end of the turn: %q", f.Texts())
				}
				f.completeTurn("prompt")
			}
			f.Advance(2 * time.Minute)
			if f.HasText("I will check the docs.") || !f.HasText("Worked for 1m 23s") || !f.HasText("See the manual.") ||
				f.HasText("Working for ") || f.HasText("web_search") || f.HasText("Reasoning") {
				t.Fatalf("wrong settled turn: %q", f.Texts())
			}
			f.receive(teststream.UserText("", "next", "Thanks")...)
			f.beginTurn("next")
			f.receive(teststream.AssistantText("", "answer", "You're welcome", true)...)
			f.completeTurn("next")
			var folds int
			for _, row := range f.pane.ui.rows {
				if row.header != nil && row.header.expandable {
					folds++
				}
			}
			if folds != 1 {
				t.Fatalf("plain reply added a fold: %q", f.Texts())
			}
		})
	}
}

func TestTurnFoldKeepsHeadingInPlace(t *testing.T) {
	for _, phone := range []bool{false, true} {
		t.Run(fmt.Sprintf("phone=%t", phone), func(t *testing.T) {
			w, h := 760, 530
			if phone {
				w, h = 375, 812
			}
			f := newHarness(t, w, h, true)
			f.ready(t)
			if phone {
				f.pane.phone = true
				f.UsePointer(ui.PointerTouch, 1)
				f.SetInsets(44, 0, 330, 0)
			}
			// Exercise FollowEnd with an already scrollable transcript.
			for i := range 32 {
				teststream.Apply(f.pane.store, teststream.UserText("", fmt.Sprintf("old-%d", i), fmt.Sprintf("old prompt %d", i))...)
			}
			f.receive(teststream.UserText("", "q", "核对文档")...)
			f.beginTurn("q")
			checkToolSpacing := func(first, second string) {
				t.Helper()
				a := f.bounds(t, ui.RoleDisclosure, first+" · 已完成")
				b := f.bounds(t, ui.RoleDisclosure, second+" · 已完成")
				if gap := b.Y - (a.Y + a.H); a.H == 0 || b.H == 0 || gap < -.5 || gap > .5 {
					t.Errorf("expected adjacent tool controls, got gap %.1f between %+v and %+v", gap, a, b)
				}
			}
			f.receive(teststream.AssistantText("q", "intro", "我先查阅文档。", false)...)
			for i := range 40 {
				id := fmt.Sprintf("search_%02d", i)
				batch := id
				if i == 0 {
					batch = "intro"
				}
				teststream.Apply(f.pane.store, teststream.ToolCall("q", batch, 0, id, id, "", "")...)
				teststream.Apply(f.pane.store, teststream.ToolResult("q", id+"-result", batch, id, "done", "done", ""))
			}
			f.Frame()
			f.Advance(time.Second)
			checkToolSpacing("search_38", "search_39")
			f.receive(
				teststream.TextStart("", protocol.TextMessageStartPayload{MessageID: "reply", Role: "assistant"}),
				teststream.TextContent("", "reply", "文档已核对。"),
				teststream.TextEnd("", protocol.TextMessageEndPayload{
					MessageID:       "reply",
					TextEndMetadata: protocol.TextEndMetadata{Usage: &protocol.UsageMeta{ElapsedMS: 83000}},
				}),
			)
			f.completeTurn("q")
			const label = "工作了 1 分 23 秒"
			before := f.bounds(t, ui.RoleDisclosure, label)
			f.snapshot(t, fmt.Sprintf("worked-closed-%t", phone))
			f.openWork(t)
			checkToolSpacing("search_00", "search_01")
			after := f.bounds(t, ui.RoleDisclosure, label)
			tool := f.bounds(t, ui.RoleDisclosure, "search_00 · 已完成")
			editor := f.bounds(t, ui.RoleTextField, "消息")
			if !f.HasText("我先查阅文档。") || after.Y != before.Y || tool.H == 0 || tool.Y < after.Y+after.H ||
				tool.Y+tool.H > editor.Y ||
				f.HasText("search_39") {
				t.Fatalf(
					"lost fold anchor or virtualization: before=%v after=%v first=%v editor=%v",
					before,
					after,
					tool,
					editor,
				)
			}
			f.snapshot(t, fmt.Sprintf("worked-open-%t", phone))
			if phone {
				// The whitespace beside the caption is also a touch target.
				x, y := float32(w)*.72, after.Y+after.H/2
				f.FingerDown(x, y)
				f.FingerUp(x, y)
			} else {
				f.Key(0, ui.KeyEnter)
			}
			f.Advance(time.Second)
			if f.HasText("我先查阅文档。") || f.HasText("search_00") || !f.HasText("文档已核对。") {
				t.Fatalf("could not close the turn: %q", f.Texts())
			}
		})
	}
}

func TestTurnFoldSteerAndInterruption(t *testing.T) {
	start := time.Date(2026, 10, 10, 13, 23, 0, 0, time.UTC)
	messages := []*store.ChatMessage{
		{TurnID: "q", ID: "q", Kind: "user", CreatedAt: start},
		{TurnID: "q", ID: "work", Kind: "thought", Done: true},
		{TurnID: "q", ID: "question", Kind: "approval", ApprovalCard: &store.ApprovalCard{Status: "denied"}},
		{TurnID: "q", ID: "instruction", Kind: "user", Steered: true, CreatedAt: start.Add(8 * time.Second)},
		{TurnID: "q", ID: "tool", Kind: "tool", Tag: "tool_result", ToolCard: &store.ToolCard{State: "done"}},
		{TurnID: "q", ID: "card", Kind: "genui"},
		{TurnID: "q", ID: "reply", Kind: "assistant", Done: true},
	}
	p := new(Pane)
	turn := store.Turn{Status: protocol.TurnCompleted, StartedAt: start, CompletedAt: start.Add(12 * time.Second)}
	s := store.Snapshot{Messages: messages, CurrentTurnID: "q", Turns: map[string]store.Turn{"q": turn}}
	rows := p.timelineRows(s)
	if len(rows) != 6 || rows[1].header == nil || rows[1].header.elapsedMS != 12000 ||
		rows[2].message != messages[3] ||
		rows[3].header == nil || rows[3].header.label(locales.In("en")) != "Continued for 4s" ||
		rows[4].message != messages[5] || rows[5].message != messages[6] {
		t.Fatalf("wrong turn segments: %+v", rows)
	}
	p.ui.expandedTurns = map[turnKey]bool{rows[3].header.key: true}
	rows = p.timelineRows(s)
	if len(rows) != 7 || rows[1].header.expanded || rows[4].message != messages[4] {
		t.Fatalf("steer expansion changed the previous segment: %+v", rows)
	}
	turn.Status = protocol.TurnStopped
	s.Turns["q"] = turn
	rows = p.timelineRows(s)
	if len(rows) != 8 || rows[1].header == nil || rows[1].header.expandable ||
		rows[1].header.label(locales.In("en")) != "Worked for 12s" ||
		rows[2].message != messages[1] || rows[5].message != messages[4] {
		t.Fatalf("interrupted work should stay visible below the duration: %+v", rows)
	}
	s.Messages = append(messages, &store.ChatMessage{TurnID: "next", ID: "next", Kind: "user"})
	s.CurrentTurnID = "next"
	rows = p.timelineRows(s)
	if rows[1].header == nil || rows[1].header.label(locales.In("en")) != "Worked for 12s" {
		t.Fatalf("wrong interrupted turn: %+v", rows)
	}
}

func TestQueuedPromptDoesNotSplitRunningTurn(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.ready(t)
	f.receive(teststream.UserText("", "first", "first")...)
	f.beginTurn("first")
	f.receive(teststream.Thought("first", "step", "thinking", true)...)
	f.receive(teststream.AssistantText("first", "partial", "interim", true)...)
	f.receive(
		teststream.TextStart(
			"",
			protocol.TextMessageStartPayload{
				MessageID:         "next",
				Role:              "user",
				TextStartMetadata: protocol.TextStartMetadata{Queued: true},
			},
		),
		teststream.TextContent("", "next", "next"),
	)
	if f.HasText("工作了 ") || !f.HasText("思考过程") || !f.HasText("已工作 ") {
		t.Fatalf("queue ended live work: %q", f.Texts())
	}
	live := f.pane.ui.rows
	if len(live) != 5 || live[1].header == nil || live[1].header.status != protocol.TurnRunning ||
		live[2].message.ID != "step" || live[4].message.ID != "next" {
		t.Fatalf("timer moved below the active turn or queued input: %+v", live)
	}
	f.receive(teststream.InputAck("next", ""))
	f.receive(teststream.ToolCall("first", "tool", 0, "call", "read_file", "", "")...)
	f.receive(teststream.ToolResult("first", "result", "tool", "call", "done", "", ""))
	f.receive(teststream.Failover("first", protocol.ModelFailoverEventValue{MessageID: "switch", Summary: "retrying"}))
	f.completeTurn("first")
	f.receive(
		teststream.TextStart("first", protocol.TextMessageStartPayload{MessageID: "reply", Role: "assistant"}),
		teststream.TextContent("first", "reply", "first reply"),
		teststream.TextEnd("first", protocol.TextMessageEndPayload{
			MessageID: "reply", TextEndMetadata: protocol.TextEndMetadata{Usage: &protocol.UsageMeta{ElapsedMS: 2375}},
		}),
	)
	rows := f.pane.ui.rows
	if len(rows) != 4 || rows[1].header == nil || !rows[1].header.expandable || rows[1].header.key != live[1].header.key ||
		rows[1].header.elapsedMS != 2375 || f.HasText("interim") ||
		rows[2].message.ID != "reply" || rows[3].message.ID != "next" ||
		f.HasText("retrying") ||
		f.HasText("read_file") {
		t.Fatalf("wrong queued reply or fold: %q", f.Texts())
	}
	f.openWork(t)
	if !f.HasText("interim") || !f.HasText("retrying") || !f.HasText("read_file") {
		t.Fatalf("missing steps after expansion: %q", f.Texts())
	}
}

func TestTurnStoppedAfterOnlySteeredWork(t *testing.T) {
	s := store.Snapshot{
		CurrentTurnID: "next",
		Turns:         map[string]store.Turn{"q": {Status: protocol.TurnStopped, ElapsedMS: 2000}},
		Messages: []*store.ChatMessage{
			{ID: "q", TurnID: "q", Kind: "user"},
			{ID: "instruction", TurnID: "q", Kind: "user", Steered: true},
			{ID: "tool", TurnID: "q", Kind: "tool", Tag: "tool_result", ToolCard: &store.ToolCard{State: "done"}},
			{ID: "next", TurnID: "next", Kind: "user"},
		},
	}
	rows := new(Pane).timelineRows(s)
	if len(rows) != 4 || rows[2].header == nil || rows[2].header.label(locales.In("en")) != "Worked for 2s" {
		t.Fatalf("missing duration after steer: %+v", rows)
	}
}

func TestTurnOutcomesAndUnknownDuration(t *testing.T) {
	t.Run("gateway error", func(t *testing.T) {
		f := newHarness(t, 760, 530, true)
		f.ready(t)
		f.beginTurn("q")
		f.receive(teststream.Thought("", "work", "checking", false)...)
		f.receive(teststream.InTurn("q", teststream.InputRejected("err", "", "gateway unavailable"))...)
		f.receive(teststream.UserText("", "next", "retry")...)
		if !f.HasText("执行失败") || f.HasText("你在 ") || f.HasText("你停止了") || f.HasText("已工作 ") {
			t.Fatalf("error described as user stop: %q", f.Texts())
		}
	})
	t.Run("missing tool result", func(t *testing.T) {
		f := newHarness(t, 760, 530, true)
		f.ready(t)
		f.beginTurn("q")
		f.receive(teststream.ToolCall("", "batch", 0, "read", "read_file", "", "")...)
		f.completeTurn("q")
		f.receive(teststream.AssistantText("q", "reply", "answer", true)...)
		if f.HasText("read_file") {
			t.Fatalf("unconfirmed call outside work: %q", f.Texts())
		}
		label := f.openWork(t)
		if !f.HasText("read_file · 没有返回内容") || f.HasText("read_file · 已完成") {
			t.Fatalf("unconfirmed call counted as success: %q", f.Texts())
		}
		f.click(t, label)
		f.Advance(time.Second)
		f.receive(teststream.ToolResult("q", "result", "batch", "read", "ok", "", ""))
		if f.HasText("read_file") {
			t.Fatalf("confirmed tool not folded: %q", f.Texts())
		}
	})
	t.Run("partial history", func(t *testing.T) {
		at := time.UnixMilli(10000)
		p := new(Pane)
		rows := p.timelineRows(store.Snapshot{HistoryBefore: 1, Messages: []*store.ChatMessage{
			{ID: "a:thought", Kind: "thought", Done: true, CreatedAt: at},
			{ID: "a", Kind: "assistant", Text: "answer", Done: true, CreatedAt: at},
		}})
		if len(rows) != 2 || rows[0].header == nil || rows[0].header.label(locales.In("zh-Hans")) != "已工作" {
			t.Fatalf("invented duration: %+v", rows)
		}
	})
}

func TestWorkHeaderFollowsPromptBeforeStreamingBody(t *testing.T) {
	for _, phone := range []bool{false, true} {
		t.Run(fmt.Sprintf("phone=%t", phone), func(t *testing.T) {
			f := testGateway(t)
			if phone {
				f.startOn(t, 375, 812, true, true, nil)
				f.UsePointer(ui.PointerTouch, 1)
				f.SetInsets(44, 0, 280, 0)
			} else {
				f.start(t, 760, 530, true, nil)
			}
			f.ready(t)
			f.receive(teststream.UserText("", "q", "普通问题")...)
			f.beginTurn("q")
			f.receive(teststream.AssistantText("q", "a", "普通回答", false)...)
			check := func(label string) {
				t.Helper()
				all := strings.Join(f.Texts(), "\n")
				prompt, heading, body := strings.Index(all, "普通问题"), strings.Index(all, label), strings.Index(all, "普通回答")
				if prompt < 0 || heading <= prompt || body <= heading || strings.Count(all, label) != 1 {
					t.Fatalf("expected question, time and answer: %q", f.Texts())
				}
				for _, a := range f.AccessAll() {
					if a.Role == ui.RoleDisclosure && strings.HasPrefix(a.Name, label) {
						t.Fatal("plain text cannot expand into any steps")
					}
				}
			}
			check("已工作 ")
			f.receive(
				teststream.TextContent("q", "a", "。"),
				teststream.TextEnd("q", protocol.TextMessageEndPayload{MessageID: "a"}),
				teststream.RunFinished("q", protocol.TurnCompleted, 3250),
			)
			check("工作了 3.3 秒")
			f.Advance(time.Minute)
			if f.HasText("已工作 ") {
				t.Fatal("timer still ticking after completion")
			}
			check("工作了 3.3 秒")
		})
	}
}

func TestStopBeforeReplyRendersOnlyThePrompt(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.ready(t)
	f.receive(teststream.UserText("", "first", "hi")...)
	f.beginTurn("first")
	f.receive(teststream.RunFinished("first", protocol.TurnStopped, 1300))
	f.receive(teststream.UserText("", "second", "刚才发送了什么")...)
	if f.HasText("你停止了") || f.HasText("你在 ") || f.HasText("工作了 ") || !f.HasText("hi") || len(f.pane.ui.rows) != 2 {
		t.Fatalf("empty stopped reply added a row or notice: %q", f.Texts())
	}
}

func TestLeadingPromptsShareStableHeader(t *testing.T) {
	for _, owner := range []string{"first", "second"} {
		s := store.Snapshot{CurrentTurnID: owner, Typing: true, Turns: map[string]store.Turn{owner: {Status: protocol.TurnRunning}},
			Messages: []*store.ChatMessage{
				{Kind: "user", ID: "first", TurnID: owner, Steered: owner != "first"},
				{Kind: "user", ID: "second", TurnID: owner, Steered: owner != "second"},
			},
		}
		p := new(Pane)
		check := func() {
			t.Helper()
			rows := p.timelineRows(s)
			if len(rows) != len(s.Messages)+1 || rows[0].message != s.Messages[0] || rows[1].message != s.Messages[1] ||
				rows[2].header == nil || rows[2].header.key != turnKey(owner) {
				t.Fatalf("lost the turn-owned clock for %s: %+v", owner, rows)
			}
		}
		check()
		s.Typing = false
		s.Turns = map[string]store.Turn{owner: {Status: protocol.TurnCompleted, ElapsedMS: 4300}}
		s.Messages = append(s.Messages, &store.ChatMessage{Kind: "assistant", ID: "answer", TurnID: owner, Text: "done", Done: true})
		check()
		s.CurrentTurnID = ""
		check()
	}
}

func TestSteeringClockUsesServerInjectionTime(t *testing.T) {
	for _, skew := range []time.Duration{-5 * time.Minute, 5 * time.Minute} {
		t.Run(skew.String(), func(t *testing.T) {
			f := newHarness(t, 760, 530, true)
			f.ready(t)
			s := f.pane.store
			gw, chat := s.ActiveSession()
			start := time.UnixMilli(1800000000000)
			emit := func(offset time.Duration, frames ...protocol.StreamFrame) {
				teststream.Apply(s, teststream.At(start.Add(offset), frames...)...)
			}
			emit(0, teststream.UserText("", "q", "q")...)
			emit(0, teststream.RunStarted("q", start))
			emit(time.Second, teststream.Thought("q", "a", "first", false)...)
			emit(5*time.Second+skew, teststream.UserText("", "follow", "follow")...)
			scope, _ := json.Marshal(map[string]string{"chat_id": chat.ChatID, "message_id": "q"})
			s.ApplyControlEvent(gw, protocol.ControlEvent{Kind: protocol.SteeringInjectedEvent, Time: start.Add(5 * time.Second),
				Scope: scope, Payload: json.RawMessage(`{"turn_id":"q","message_ids":["follow"]}`)})
			emit(6*time.Second, teststream.Thought("q", "b", "second", false)...)
			emit(8*time.Second, teststream.RunFinished("q", protocol.TurnCompleted, 8000))
			f.Frame()
			if !f.HasText("工作了 8 秒") || !f.HasText("继续工作了 3 秒") {
				t.Fatalf("clock offset changed the duration: %q", f.Texts())
			}
		})
	}
}

func TestCompletedCardKeepsHeadingWithoutAnExtraTextRow(t *testing.T) {
	p := new(Pane)
	card := &store.ChatMessage{ID: "card:one", TurnID: "q", Kind: "genui", GenUIItem: &genui.Item{}, Done: true}
	s := store.Snapshot{
		Messages:      []*store.ChatMessage{{ID: "q", TurnID: "q", Kind: "user", Done: true}, card},
		CurrentTurnID: "q", Typing: true,
		Turns: map[string]store.Turn{"q": {Status: protocol.TurnRunning}},
	}
	for _, status := range []protocol.TurnStatus{protocol.TurnRunning, protocol.TurnCompleted} {
		rows := p.timelineRows(s)
		if len(rows) != 3 || rows[1].header == nil || rows[1].header.status != status || rows[1].header.expandable || rows[2].message != card || rows[2].waiting {
			t.Fatalf("card-only turn %s lost its heading or row: %+v", status, rows)
		}
		if status == protocol.TurnCompleted && rows[1].header.elapsedMS != 3210 {
			t.Fatal("missing measured duration on replay")
		}
		s.CurrentTurnID, s.Typing = "", false
		s.Turns["q"] = store.Turn{Status: protocol.TurnCompleted, ElapsedMS: 3210}
	}
}

func TestPlainReplyKeepsSingleDurationAcrossDeliveryAndReplay(t *testing.T) {
	p := new(Pane)
	s := store.Snapshot{
		CurrentTurnID: "q", Typing: true, Turns: map[string]store.Turn{"q": {Status: protocol.TurnRunning}},
		Messages: []*store.ChatMessage{{ID: "q", TurnID: "q", Kind: "user", Done: true}},
	}
	check := func(want int, running bool) {
		t.Helper()
		rows := p.timelineRows(s)
		if len(rows) != want || rows[1].header == nil || rows[1].header.key != "q" || rows[1].header.expandable {
			t.Fatalf("wrong time row: %+v", rows)
		}
		h := rows[1].header
		if (h.status == protocol.TurnRunning) != running || !running && h.label(locales.In("zh-Hans")) != "工作了 32 秒" {
			t.Fatalf("wrong duration: %+v", h)
		}
	}
	check(2, true)
	s.Typing = false
	s.Turns = map[string]store.Turn{"q": {Status: protocol.TurnCompleted, ElapsedMS: 32000}}
	check(2, false)
	s.Messages = append(s.Messages, &store.ChatMessage{ID: "a", TurnID: "q", Kind: "assistant", Text: "first", Done: true})
	check(3, false)
	s.CurrentTurnID = ""
	s.Messages = append(s.Messages, &store.ChatMessage{ID: "a:1", TurnID: "q", Kind: "assistant", Text: "second", Done: true})
	check(4, false)
}

// A tool message is a display row, even when its parent also supplied text.
// Expanding the work must not change the text copied from the reply footer.
func TestTurnWorkSeparatesNarrationAndAnswer(t *testing.T) {
	text := func(id string) *store.ChatMessage {
		return &store.ChatMessage{ID: id, Kind: "assistant", TurnID: "q", Done: true, Text: id}
	}
	call := func(id, parent string) *store.ChatMessage {
		return &store.ChatMessage{
			ID:       id,
			Kind:     "tool",
			TurnID:   "q",
			Done:     true,
			ToolCard: &store.ToolCard{ParentMessageID: parent, State: "done"},
		}
	}
	file := text("caption")
	file.Media = []protocol.Attachment{{Type: "file", Filename: "report.pdf"}}
	for _, tc := range []struct {
		name           string
		messages       []*store.ChatMessage
		visible, reply string
	}{
		{"parallel", []*store.ChatMessage{text("intro"), call("a", "intro"), call("b", "intro"), text("answer")}, "answer", "answer"},
		{"multi-step", []*store.ChatMessage{text("plan"), call("a", "plan"), text("checking"), call("b", "checking"), text("one"), text("two")}, "one two", "one\n\ntwo"},
		{"same-parent", []*store.ChatMessage{text("checking"), call("a", "checking")}, "", ""},
		{"segments-before-tool", []*store.ChatMessage{text("opening"), text("checking"), call("a", "checking")}, "", ""},
		{"steered", []*store.ChatMessage{text("intro"), call("a", "intro"), {Kind: "user", ID: "steer", TurnID: "q", Steered: true}, text("checking"), call("b", "checking"), text("final")}, "steer final", "final"},
		{"attachment", []*store.ChatMessage{file, text("intro"), call("a", "intro"), text("answer")}, "caption answer", "caption\n\nanswer"},
		{"no-text", []*store.ChatMessage{call("a", "parent")}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := new(Pane)
			snap := store.Snapshot{
				Turns:    map[string]store.Turn{"q": {Status: protocol.TurnCompleted}},
				Messages: tc.messages,
			}
			for _, open := range []bool{false, true} {
				p.ui.expandedTurns = map[turnKey]bool{"q": open, "steer": open}
				rows := p.timelineRows(snap)
				var visible []string
				var reply string
				for _, row := range rows {
					if row.message != nil {
						visible = append(visible, row.message.ID)
					}
					if row.footer != nil {
						reply = row.footer.text
					}
				}
				want := tc.visible
				if open {
					var all []string
					for _, m := range tc.messages {
						all = append(all, m.ID)
					}
					want = strings.Join(all, " ")
				}
				if strings.Join(visible, " ") != want || reply != tc.reply {
					t.Fatalf("open=%v, visible=%v, copy=%q, expected %q, %q", open, visible, reply, want, tc.reply)
				}
			}
		})
	}
}

func TestLiveToolParentHasNoReplyActionsAndStillWaits(t *testing.T) {
	pane := new(Pane)
	rows := pane.timelineRows(store.Snapshot{
		Typing: true, CurrentTurnID: "q", Turns: map[string]store.Turn{"q": {Status: protocol.TurnRunning}},
		Messages: []*store.ChatMessage{
			{ID: "q", TurnID: "q", Kind: "user"},
			{ID: "m", TurnID: "q", Kind: "assistant", Text: "Checking", Done: true},
			{ID: "c", TurnID: "q", Kind: "tool", ToolCard: &store.ToolCard{ParentMessageID: "m", State: "run"}},
		},
	})
	if len(rows) != 4 || !rows[2].work || rows[2].footer != nil || !rows[3].waiting {
		t.Fatalf("the work should stay visible above the waiting indicator: %+v", rows)
	}
}
