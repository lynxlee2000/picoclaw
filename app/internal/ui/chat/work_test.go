package chat

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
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

func TestTurnFoldDeliveryOrder(t *testing.T) {
	for _, stopFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("stop-first=%t", stopFirst), func(t *testing.T) {
			f := newHarness(t, 760, 530, true)
			f.ready(t)
			f.SetLocale("en")
			f.receive("message.create", "prompt", map[string]any{"role": "user", "content": "Look up the docs"})
			f.beginTurn("prompt")
			f.receive("message.create", "reason", map[string]any{"kind": "thought", "content": "Looking up the reference."})
			f.receive("message.create", "tool", map[string]any{"kind": "tool_calls", "tool_calls": []any{testToolCall("call", "web_search", "")}})
			f.receive("message.create", "result", map[string]any{"kind": "tool_result", "tool_batch_id": "tool", "tool_call_id": "call", "content": "result"})
			if !f.HasText("Working for ") || !f.HasText("web_search") || f.HasText("Worked for ") {
				t.Fatalf("expected live activity: %q", f.Texts())
			}
			if stopFirst {
				f.completeTurn("prompt")
			}
			f.receive("message.create", "reply", map[string]any{"turn_id": "prompt", "content": "See the manual.", "final": true,
				"usage": map[string]any{"elapsed_ms": 83000, "duration_ms": 1000}})
			if !stopFirst {
				if !f.HasText("web_search") || !f.HasText("Working for ") || f.HasText("Worked for ") {
					t.Fatalf("folded before the end of the turn: %q", f.Texts())
				}
				f.completeTurn("prompt")
			}
			f.Advance(2 * time.Minute)
			if !f.HasText("Worked for 1m 23s") || !f.HasText("See the manual.") ||
				f.HasText("Working for ") || f.HasText("web_search") || f.HasText("Reasoning") {
				t.Fatalf("wrong settled turn: %q", f.Texts())
			}
			f.receive("message.create", "next", map[string]any{"role": "user", "content": "Thanks"})
			f.beginTurn("next")
			f.receive("message.create", "answer", map[string]any{"content": "You're welcome", "final": true})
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
				f.pane.store.ApplyPicoFrame(protocol.PicoFrame{Type: "message.create", ID: fmt.Sprintf("old-%d", i),
					Payload: map[string]any{"role": "user", "content": fmt.Sprintf("old prompt %d", i)}})
			}
			f.receive("message.create", "q", map[string]any{"role": "user", "content": "核对文档"})
			f.beginTurn("q")
			checkToolSpacing := func(first, second string) {
				t.Helper()
				a := f.bounds(t, ui.RoleDisclosure, first+" · 已完成")
				b := f.bounds(t, ui.RoleDisclosure, second+" · 已完成")
				if gap := b.Y - (a.Y + a.H); a.H == 0 || b.H == 0 || gap < -.5 || gap > .5 {
					t.Errorf("expected adjacent tool controls, got gap %.1f between %+v and %+v", gap, a, b)
				}
			}
			for i := range 40 {
				id := fmt.Sprintf("search_%02d", i)
				f.pane.store.ApplyPicoFrame(protocol.PicoFrame{Type: "message.create", ID: id, Payload: map[string]any{"kind": "tool_calls", "turn_id": "q", "tool_calls": []any{testToolCall(id, id, "")}}})
				f.pane.store.ApplyPicoFrame(protocol.PicoFrame{Type: "message.create", ID: id + "-result", Payload: map[string]any{"kind": "tool_result", "turn_id": "q", "tool_batch_id": id, "tool_call_id": id, "content": "done", "state": "done"}})
			}
			f.Frame()
			f.Advance(time.Second)
			checkToolSpacing("search_38", "search_39")
			f.receive("message.create", "reply", map[string]any{"content": "文档已核对。", "final": true,
				"usage": map[string]any{"elapsed_ms": 83000}})
			f.completeTurn("q")
			const label = "工作了 1 分 23 秒"
			before := f.bounds(t, ui.RoleDisclosure, label)
			f.snapshot(t, fmt.Sprintf("worked-closed-%t", phone))
			f.openWork(t)
			checkToolSpacing("search_00", "search_01")
			after := f.bounds(t, ui.RoleDisclosure, label)
			tool := f.bounds(t, ui.RoleDisclosure, "search_00 · 已完成")
			editor := f.bounds(t, ui.RoleTextField, "消息")
			if after.Y != before.Y || tool.H == 0 || tool.Y < after.Y+after.H || tool.Y+tool.H > editor.Y || f.HasText("search_39") {
				t.Fatalf("lost fold anchor or virtualization: before=%v after=%v first=%v editor=%v", before, after, tool, editor)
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
			if f.HasText("search_00") || !f.HasText("文档已核对。") {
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
		{TurnID: "q", ID: "question", Kind: "approval"},
		{TurnID: "q", ID: "instruction", Kind: "user", Steered: true, CreatedAt: start.Add(8 * time.Second)},
		{TurnID: "q", ID: "tool", Kind: "tool", Tag: "tool_result", ToolCard: &store.ToolCard{State: "done"}},
		{TurnID: "q", ID: "card", Kind: "a2ui"},
		{TurnID: "q", ID: "reply", Kind: "assistant", Done: true},
	}
	p := new(Pane)
	turn := store.Turn{Status: protocol.TurnCompleted, StartedAt: start, CompletedAt: start.Add(12 * time.Second)}
	s := store.Snapshot{Messages: messages, CurrentTurnID: "q", Turns: map[string]store.Turn{"q": turn}}
	rows := p.timelineRows(s)
	if len(rows) != 7 || rows[1].header == nil || rows[1].header.elapsedMS != 12000 ||
		rows[2].message != messages[2] || rows[3].message != messages[3] ||
		rows[4].header == nil || rows[4].header.label(locales.In("en")) != "Continued for 4s" ||
		rows[5].message != messages[5] || rows[6].message != messages[6] {
		t.Fatalf("wrong turn segments: %+v", rows)
	}
	p.ui.expandedTurns = map[turnKey]bool{rows[4].header.key: true}
	rows = p.timelineRows(s)
	if len(rows) != 8 || rows[1].header.expanded || rows[5].message != messages[4] {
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
	f.receive("message.create", "first", map[string]any{"role": "user", "content": "first"})
	f.beginTurn("first")
	f.receive("message.create", "step", map[string]any{"kind": "thought", "turn_id": "first", "content": "thinking", "final": true})
	f.receive("message.create", "partial", map[string]any{"turn_id": "first", "content": "interim", "final": true})
	f.receive("message.create", "next", map[string]any{"role": "user", "content": "next", "queued": true})
	if f.HasText("工作了 ") || !f.HasText("思考过程") || !f.HasText("已工作 ") {
		t.Fatalf("queue ended live work: %q", f.Texts())
	}
	live := f.pane.ui.rows
	if len(live) != 5 || live[1].header == nil || live[1].header.status != protocol.TurnRunning ||
		live[2].message.ID != "step" || live[4].message.ID != "next" {
		t.Fatalf("timer moved below the active turn or queued input: %+v", live)
	}
	f.receive("message.ack", "next", nil)
	f.receive("message.create", "tool", map[string]any{"turn_id": "first", "kind": "tool_calls", "tool_calls": []any{testToolCall("call", "read_file", "")}})
	f.receive("message.create", "result", map[string]any{"turn_id": "first", "kind": "tool_result", "tool_batch_id": "tool", "tool_call_id": "call", "content": "done"})
	f.receive("message.create", "switch", map[string]any{"kind": "model_failover", "turn_id": "first", "content": "retrying"})
	f.completeTurn("first")
	f.receive("message.create", "reply", map[string]any{"turn_id": "first", "content": "first reply", "final": true, "usage": map[string]any{"elapsed_ms": 2375}})
	rows := f.pane.ui.rows
	if len(rows) != 6 || rows[1].header == nil || !rows[1].header.expandable || rows[1].header.key != live[1].header.key ||
		rows[1].header.elapsedMS != 2375 || rows[3].message.ID != "switch" ||
		rows[4].message.ID != "reply" || rows[5].message.ID != "next" || !f.HasText("retrying") || f.HasText("read_file") {
		t.Fatalf("wrong queued reply or fold: %q", f.Texts())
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
		f.receive("message.create", "work", map[string]any{"kind": "thought", "content": "checking"})
		f.receive("error", "err", map[string]any{"turn_id": "q", "message": "gateway unavailable"})
		f.receive("message.create", "next", map[string]any{"role": "user", "content": "retry"})
		if !f.HasText("执行失败") || f.HasText("你在 ") || f.HasText("你停止了") || f.HasText("已工作 ") {
			t.Fatalf("error described as user stop: %q", f.Texts())
		}
	})
	t.Run("missing tool result", func(t *testing.T) {
		f := newHarness(t, 760, 530, true)
		f.ready(t)
		f.beginTurn("q")
		f.receive("message.create", "batch", map[string]any{"kind": "tool_calls", "tool_calls": []any{testToolCall("read", "read_file", "")}})
		f.completeTurn("q")
		f.receive("message.create", "reply", map[string]any{"turn_id": "q", "content": "answer", "final": true})
		if !f.HasText("read_file") || f.HasText("read_file · 已完成") || f.HasText("工作了 ") {
			t.Fatalf("unconfirmed call counted as success: %q", f.Texts())
		}
		f.receive("message.create", "result", map[string]any{"kind": "tool_result", "turn_id": "q", "tool_batch_id": "batch", "tool_call_id": "read", "content": "ok"})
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
			f.receive("message.create", "q", map[string]any{"role": "user", "content": "普通问题"})
			f.beginTurn("q")
			f.receive("message.create", "a", map[string]any{"turn_id": "q", "content": "普通回答"})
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
			f.receive("message.update", "a", map[string]any{"turn_id": "q", "content": "普通回答", "final": true})
			f.receive("typing.stop", "", map[string]any{"turn_id": "q", "turn_status": "completed", "elapsed_ms": 3250})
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
	f.receive("message.create", "first", map[string]any{"role": "user", "content": "hi"})
	f.beginTurn("first")
	f.receive("typing.stop", "", map[string]any{"turn_id": "first", "turn_status": "stopped", "elapsed_ms": 1300})
	f.receive("message.create", "second", map[string]any{"role": "user", "content": "刚才发送了什么"})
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
			emit := func(typ, id string, offset time.Duration, payload map[string]any) {
				s.ApplyPicoFrame(protocol.PicoFrame{Type: typ, ID: id, Timestamp: start.Add(offset).UnixMilli(), Payload: payload})
			}
			emit("message.create", "q", 0, map[string]any{"role": "user", "content": "q"})
			emit("typing.start", "", 0, map[string]any{"turn_id": "q", "started_at": start.UnixMilli()})
			emit("message.create", "a", time.Second, map[string]any{"kind": "thought", "content": "first", "turn_id": "q"})
			emit("message.create", "follow", 5*time.Second+skew, map[string]any{"role": "user", "content": "follow"})
			scope, _ := json.Marshal(map[string]string{"chat_id": chat.ChatID, "message_id": "q"})
			s.ApplyControlEvent(gw, protocol.ControlEvent{Kind: protocol.SteeringInjectedEvent, Time: start.Add(5 * time.Second),
				Scope: scope, Payload: json.RawMessage(`{"turn_id":"q","message_ids":["follow"]}`)})
			emit("message.create", "b", 6*time.Second, map[string]any{"kind": "thought", "content": "second", "turn_id": "q"})
			emit("typing.stop", "", 8*time.Second, map[string]any{"turn_id": "q", "turn_status": "completed", "elapsed_ms": 8000})
			f.Frame()
			if !f.HasText("工作了 8 秒") || !f.HasText("继续工作了 3 秒") {
				t.Fatalf("clock offset changed the duration: %q", f.Texts())
			}
		})
	}
}

func TestCompletedCardKeepsHeadingWithoutAnExtraTextRow(t *testing.T) {
	p := new(Pane)
	card := &store.ChatMessage{ID: "card:one", TurnID: "q", Kind: "a2ui", Done: true}
	s := store.Snapshot{
		Messages:      []*store.ChatMessage{{ID: "q", TurnID: "q", Kind: "user", Done: true}, card},
		CurrentTurnID: "q", Typing: true,
		Turns: map[string]store.Turn{"q": {Status: protocol.TurnRunning}},
	}
	for _, status := range []protocol.TurnStatus{protocol.TurnRunning, protocol.TurnCompleted} {
		rows := p.timelineRows(s)
		if len(rows) != 3 || rows[1].header == nil || rows[1].header.status != status || rows[1].header.expandable || rows[2].message != card {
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
