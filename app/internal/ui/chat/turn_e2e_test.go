package chat

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/agent"
	"github.com/sipeed/picoclaw/pkg/channels/pico"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

// Hold the second model call after a real tool result. No sleeps or live
// credentials are needed to exercise the channel and HTTP cancellation.
type turnProvider struct {
	messageProvider
	waiting       chan struct{}
	release       chan struct{}
	split         bool
	failAfterTool bool
}

func (p *turnProvider) Chat(ctx context.Context, messages []providers.Message, tools []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	if p.failAfterTool && messages[len(messages)-1].Role == "tool" {
		return nil, errors.New("bad request: test provider refused follow-up")
	}
	if messages[len(messages)-1].Role == "tool" && p.waiting != nil {
		select {
		case p.waiting <- struct{}{}:
		default:
		}
		select {
		case <-p.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	reply, err := p.messageProvider.Chat(ctx, messages, tools, model, opts)
	if err == nil && p.split && reply.Usage != nil {
		reply.Content = "第一部分" + transcript.MessageSplitMarker + "第二部分"
	}
	return reply, err
}

func startToolTurn(t *testing.T, provider *turnProvider) (*harness, string, *agent.AgentLoop) {
	t.Helper()
	f, _, al := fullStackChatWithConfig(t, provider, func(c *config.Config) { c.Agents.Defaults.SplitOnMarker = provider.split })
	if provider.release != nil {
		t.Cleanup(func() { close(provider.release) })
	}
	dir := al.GetConfig().WorkspacePath()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "guide.txt"), []byte("guide"), 0600); err != nil {
		t.Fatal(err)
	}
	id, err := f.pane.store.SendMessage("查看文档")
	if err != nil {
		t.Fatal(err)
	}
	if provider.waiting != nil {
		select {
		case <-provider.waiting:
		case <-time.After(5 * time.Second):
			t.Fatal("provider did not receive the tool result")
		}
		f.wait(t, func() bool { return f.HasText("read_file · 已完成") && f.pane.snapshot.Typing })
	}
	return f, id, al
}

func reopenTurn(t *testing.T, f *harness) {
	t.Helper()
	s := f.pane.store
	gateway, _ := s.ActiveSession()
	if err := s.NewChat(gateway); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool { return f.pane.snapshot.ChatConnected && len(f.pane.snapshot.Messages) == 0 })
	if err := s.OpenMainChat(gateway); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool {
		return f.pane.snapshot.ChatConnected && !f.pane.snapshot.ChatLoading && len(f.pane.snapshot.Messages) > 0
	})
}

func TestFullStackStopTurn(t *testing.T) {
	for _, tc := range []string{"active", "queued", "reopened"} {
		t.Run(tc, func(t *testing.T) {
			p := &turnProvider{waiting: make(chan struct{}, 1), release: make(chan struct{})}
			f, id, _ := startToolTurn(t, p)
			s := f.pane.store
			started := f.pane.snapshot.Turns[id].StartedAt
			switch tc {
			case "queued":
				next, err := s.SendMessage("继续说明，换个方向")
				if err != nil {
					t.Fatal(err)
				}
				f.wait(t, func() bool {
					for _, m := range f.pane.snapshot.Messages {
						if m.ID == next && m.Done {
							return true
						}
					}
					return false
				})
			case "reopened":
				reopenTurn(t, f)
				f.wait(t, func() bool { return f.pane.snapshot.Typing })
			}
			snap := f.pane.snapshot
			if !snap.Typing || snap.CurrentTurnID != id || snap.WaitingForReply || started.IsZero() || !snap.Turns[id].StartedAt.Equal(started) || !f.HasText("read_file") {
				t.Fatalf("lost running turn %q: current=%q, state=%+v, rows=%q", id, snap.CurrentTurnID, snap.Turns[id], f.Texts())
			}
			if r := <-s.StopTurn(s.Snapshot().CurrentTurnID); r.Err != nil {
				t.Fatal(r.Err)
			}
			f.Frame()
			snap = s.Snapshot()
			if snap.Typing || snap.Turns[id].Status != protocol.TurnStopped || !f.HasText("read_file") || f.HasText("工作了 ") {
				t.Fatalf("stop did not preserve interrupted work: %+v %q", snap.Turns[id], f.Texts())
			}
			if !f.HasText("思考过程") || f.HasText("思考已停止") {
				t.Fatalf("stop changed a completed reasoning step: %q", f.Texts())
			}
			if tc == "queued" {
				f.wait(t, func() bool { return f.HasText("已取消") && f.HasText("重新发送") })
				cancelled := f.pane.snapshot.Messages[len(f.pane.snapshot.Messages)-1]
				if !cancelled.Cancelled() || cancelled.Steered {
					t.Fatalf("queued message was not withdrawn: %+v", cancelled)
				}
				reopenTurn(t, f)
				f.wait(t, func() bool {
					return f.HasText(cancelled.Text) && f.HasText("重新发送") && f.HasText("思考过程")
				})
				f.click(t, "重新发送")
				f.wait(t, func() bool { return f.HasText("已收到引用") && !f.pane.snapshot.Typing })
				reopenTurn(t, f)
				sent := 0
				for _, m := range f.pane.snapshot.Messages {
					if m.ID == cancelled.ID {
						t.Fatal("resend reused the cancelled input ID")
					}
					if m.Kind == "user" && m.Text == cancelled.Text {
						sent++
					}
				}
				if sent != 1 {
					t.Fatalf("resent input appears %d times", sent)
				}
			}
		})
	}
}

func TestOfflineStopRestoresUnconsumedInput(t *testing.T) {
	f, active, al := startToolTurn(t, &turnProvider{waiting: make(chan struct{}, 1), release: make(chan struct{})})
	s := f.pane.store
	node, chat := s.ActiveSession()
	key, _, err := al.SessionFor(pico.ConfiguredSessionMessage(al.GetConfig(), chat.ChatID))
	if err != nil {
		t.Fatal(err)
	}
	const text = "收到确认后切换会话"
	queued, err := s.SendMessage(text)
	if err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool {
		for _, m := range f.pane.snapshot.Messages {
			if m.ID == queued {
				return m.Done && !m.Cancelled() && !m.Steered
			}
		}
		return false
	})
	if err := s.NewChat(node); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool { return f.pane.snapshot.ChatConnected && len(f.pane.snapshot.Messages) == 0 })
	if err := al.StopTurnAndWait(t.Context(), key, active); err != nil {
		t.Fatal(err)
	}
	if err := s.OpenMainChat(node); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool {
		return f.pane.snapshot.ChatConnected && !f.pane.snapshot.ChatLoading && f.HasText("重新发送")
	})
	var count int
	for _, row := range f.pane.snapshot.Messages {
		if row.ID == queued && row.Text == text && row.Cancelled() {
			count++
		}
	}
	if count != 1 || f.pane.snapshot.Typing {
		t.Fatalf("withdrawn rows=%d after offline stop, texts=%q", count, f.Texts())
	}
}

func TestFullStackSplitTurn(t *testing.T) {
	f, id, _ := startToolTurn(t, &turnProvider{split: true})
	var elapsed int64
	for _, stage := range []string{"live", "history"} {
		if stage == "history" {
			reopenTurn(t, f)
		}
		// A completed message may still be animating. The headless clock
		// needs to advance even after the store stops emitting updates.
		f.wait(t, func() bool {
			s := f.pane.snapshot
			if s.Typing || len(s.Messages) == 0 {
				return false
			}
			last := s.Messages[len(s.Messages)-1]
			return last.Done && last.Text == "第二部分" && last.UsageMeta != nil
		})
		f.Advance(time.Second)
		if !f.HasText("第二部分") {
			t.Fatalf("%s: incomplete rendered segment: %q", stage, f.Texts())
		}
		snap := f.pane.snapshot
		for _, m := range snap.Messages {
			if m.TurnID != id || !m.Done {
				t.Fatalf("%s: unexpected %s %q turn=%q done=%v", stage, m.Kind, m.ID, m.TurnID, m.Done)
			}
		}
		if stage == "live" {
			last := snap.Messages[len(snap.Messages)-1]
			if last.UsageMeta.ElapsedMS <= 0 {
				t.Fatal("final segment is missing turn usage")
			}
			elapsed = last.UsageMeta.ElapsedMS
		}
		if snap.Turns[id].ElapsedMS != elapsed || !f.HasText("第一部分") || f.HasText("read_file") {
			t.Fatalf("%s: expected %dms, got %+v %q", stage, elapsed, snap.Turns[id], f.Texts())
		}
		if len(f.pane.ui.rows) != 4 || f.pane.ui.rows[1].header == nil || f.pane.ui.rows[1].header.elapsedMS != elapsed {
			t.Fatalf("%s: expected a single fold and both segments: %q", stage, f.Texts())
		}
		f.checkButtons(t, "复制消息", 1)
		f.checkButtons(t, "引用消息", 1)
		f.checkButtons(t, "本轮用量", 1)
		f.click(t, "复制消息")
		if got := f.Clipboard(); got != "第一部分\n\n第二部分" {
			t.Errorf("%s: copied %q", stage, got)
		}
		f.click(t, "本轮用量")
		f.Frame()
		if !f.HasText("20 ↑ · 10 ↓") {
			t.Errorf("%s: missing token usage: %q", stage, f.Texts())
		}
		f.click(t, "本轮用量")
	}
}

func TestFullStackFailedTurnAfterSuccessfulTool(t *testing.T) {
	f, id, _ := startToolTurn(t, &turnProvider{failAfterTool: true})
	f.wait(t, func() bool { return f.pane.snapshot.Turns[id].Status == protocol.TurnFailed })
	reopenTurn(t, f)
	if f.pane.snapshot.Turns[id].Status != protocol.TurnFailed || !f.HasText("执行失败") || f.HasText("工作了 ") {
		t.Fatalf("failure turned into a successful turn on reload: %q", f.Texts())
	}
}

func TestFullStackSurfaceTurnID(t *testing.T) {
	p := &genScript{
		tool: "render_a2ui", narration: "I will render the forecast.", inputs: make(chan string, 1), release: make(chan struct{}),
		first: `{"text":"Forecast","messages":[{"version":"1.0","createSurface":{"catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","surfaceId":"weather","components":[{"id":"root","component":"Text","text":"Rain"}]}}]}`,
	}
	close(p.release)
	f, local, _ := newFullStackChat(t, p)
	id, err := f.pane.store.SendMessage("Render the forecast")
	if err != nil {
		t.Fatal(err)
	}
	item := committedDemo(t, f, "")
	for _, stage := range []string{"live", "history"} {
		if stage == "history" {
			reopenTurn(t, f)
		}
		if f.HasText(p.narration) {
			t.Fatalf("%s: narration outside work", stage)
		}
		f.openWork(t)
		if !f.HasText(p.narration) || !f.HasText("render_a2ui") {
			t.Fatalf("%s: missing renderer step: %q", stage, f.Texts())
		}
	}
	// Inspect the durable owner independently of the UI projection.
	c, err := local.ConnectLocal(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	session, err := c.PicoSession(t.Context(), "main")
	if err != nil {
		t.Fatal(err)
	}
	page, err := c.GetSession(t.Context(), session.Key, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range page.Messages {
		if m.SurfaceID == item.SurfaceID {
			if m.TurnID != id {
				t.Fatalf("stored canvas turn = %q, want %q", m.TurnID, id)
			}
			return
		}
	}
	t.Fatal("canvas missing from history")
}

func TestFullStackSteerSharesTurnAcrossReopen(t *testing.T) {
	p := &turnProvider{waiting: make(chan struct{}, 1), release: make(chan struct{})}
	f, id, al := startToolTurn(t, p)
	// The transport acknowledgement can precede the scheduler preparing
	// the input. Release the model only once the next iteration can take it.
	sub, ready, err := al.RuntimeEventBus().Channel().OfKind(events.KindAgentInterruptReceived).
		SubscribeChan(t.Context(), events.SubscribeOptions{Name: "test-steer-ready", Buffer: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	next, err := f.pane.store.SendMessage("继续说明")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("follow-up was not admitted")
	}
	select {
	case p.release <- struct{}{}:
	case <-time.After(5 * time.Second):
		t.Fatal("second model call exited early")
	}
	for _, stage := range []string{"live", "history"} {
		if stage == "history" {
			reopenTurn(t, f)
		}
		f.wait(t, func() bool {
			return !f.pane.snapshot.Typing && f.HasText("已收到引用") && f.HasText("已插话引导")
		})
		found := false
		for _, m := range f.pane.snapshot.Messages {
			if m.ID == next {
				found = m.Steered && !m.Queued
			}
			if m.TurnID != id {
				t.Fatalf("%s: %s belongs to %q, want %q", stage, m.Kind, m.TurnID, id)
			}
		}
		if f.HasText("我会读取项目指南。") {
			t.Fatalf("%s: tool narration escaped the fold: %q", stage, f.Texts())
		}
		f.click(t, "复制消息")
		if got := f.Clipboard(); got != "已收到引用。" {
			t.Fatalf("%s: work mixed into copied answer: %q", stage, got)
		}
		if !found {
			t.Fatalf("%s: lost the injected input", stage)
		}
	}
}
