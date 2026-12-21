package chat

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/gorilla/websocket"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/providers"
)

// The follow-up provider records the actual prompt after stop. Checking the
// rendered rows alone would miss a rollback in either context engine.
type redirectProvider struct {
	messageProvider
	afterRead chan struct{}
	release   chan struct{}
	injected  chan struct{}
	next      chan []providers.Message
}

const redirect = "换个方向，先总结已经查到的内容。"
const guidance = "只检查本地文件。"

func (p *redirectProvider) Chat(ctx context.Context, ms []providers.Message, tools []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	last := ms[len(ms)-1]
	switch {
	case strings.Contains(last.Content, redirect):
		p.next <- ms
		return &providers.LLMResponse{Content: "继续处理。"}, nil
	case strings.Contains(last.Content, guidance):
		p.injected <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	case last.Role == "tool":
		p.afterRead <- struct{}{}
		select {
		case <-p.release:
			return &providers.LLMResponse{Content: "superseded answer"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	default:
		return p.messageProvider.Chat(ctx, ms, tools, model, opts)
	}
}

func TestStopThenRedirect(t *testing.T) {
	for _, engine := range []string{"legacy", "seahorse"} {
		for _, reopen := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reopen=%t", engine, reopen), func(t *testing.T) {
				p := &redirectProvider{
					afterRead: make(chan struct{}, 1), release: make(chan struct{}),
					injected: make(chan struct{}, 1), next: make(chan []providers.Message, 1),
				}
				f, _, al := fullStackChatWithConfig(t, p, func(cfg *config.Config) { cfg.Agents.Defaults.ContextManager = engine })
				dir := al.GetConfig().WorkspacePath()
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "guide.txt"), []byte("guide-value-87423"), 0600); err != nil {
					t.Fatal(err)
				}
				s := f.pane.store
				first, err := s.SendMessage("查看项目说明。")
				if err != nil {
					t.Fatal(err)
				}
				select {
				case <-p.afterRead:
				case <-time.After(5 * time.Second):
					t.Fatal("tool did not finish")
				}
				sub, ready, err := al.RuntimeEventBus().Channel().OfKind(events.KindAgentInterruptReceived).
					SubscribeChan(t.Context(), events.SubscribeOptions{Name: "redirect-test", Buffer: 1})
				if err != nil {
					t.Fatal(err)
				}
				defer sub.Close()
				if _, err = s.SendMessage(guidance); err != nil {
					t.Fatal(err)
				}
				select {
				case <-ready:
				case <-time.After(5 * time.Second):
					t.Fatal("steer not admitted")
				}
				close(p.release)
				select {
				case <-p.injected:
				case <-time.After(5 * time.Second):
					t.Fatal("steer not injected")
				}
				if result := <-s.StopTurn(s.Snapshot().CurrentTurnID); result.Err != nil {
					t.Fatal(result.Err)
				}
				if reopen {
					reopenTurn(t, f)
					if s.Snapshot().Turns[first].Status != protocol.TurnStopped || !f.HasText("read_file") ||
						f.HasText("你停止了这次回复") || f.HasText("The user stopped") {
						t.Fatalf("wrong restored interruption: %+v %q", s.Snapshot().Turns[first], f.Texts())
					}
				}
				if _, err = s.SendMessage(redirect); err != nil {
					t.Fatal(err)
				}
				select {
				case ms := <-p.next:
					var seen []string
					for _, m := range ms {
						switch {
						case m.Role == "user" && strings.Contains(m.Content, "查看项目说明。"):
							seen = append(seen, "input")
						case m.Role == "assistant" && len(m.ToolCalls) == 1 && m.ToolCalls[0].ID == "read-guide":
							seen = append(seen, "call")
						case m.Role == "tool" && m.ToolCallID == "read-guide" && strings.Contains(m.Content, "guide-value-87423"):
							seen = append(seen, "result")
						case m.Role == "user" && strings.Contains(m.Content, guidance):
							seen = append(seen, "steer")
						case m.Role == "assistant" && strings.Contains(m.Content, "user stopped"):
							seen = append(seen, "stop")
						case m.Role == "user" && strings.Contains(m.Content, redirect):
							seen = append(seen, "redirect")
						case strings.Contains(m.Content, "superseded answer"):
							t.Fatal("unpublished answer leaked into history")
						}
					}
					if got := strings.Join(seen, " "); got != "input call result steer stop redirect" {
						t.Fatalf("model saw %q", got)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("follow-up did not reach the model")
				}
				f.wait(t, func() bool { return f.HasText("继续处理。") && !f.pane.snapshot.Typing })
			})
		}
	}
}

type partialProvider struct {
	next     chan []providers.Message
	tail     string
	produced chan struct{}
}

const firstChunk = "已完成第一步，后续还在检查。"

func (*partialProvider) GetDefaultModel() string { return "test-partial" }
func (*partialProvider) Chat(context.Context, []providers.Message, []providers.ToolDefinition, string, map[string]any) (*providers.LLMResponse, error) {
	return nil, fmt.Errorf("unexpected non-streaming call")
}
func (p *partialProvider) ChatStream(ctx context.Context, ms []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any, chunk func(string)) (*providers.LLMResponse, error) {
	if strings.Contains(ms[len(ms)-1].Content, redirect) {
		p.next <- ms
		chunk("继续处理。")
		return &providers.LLMResponse{Content: "继续处理。"}, nil
	}
	chunk(firstChunk)
	if p.tail != "" {
		chunk(firstChunk + p.tail)
		close(p.produced)
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestStopPreservesPartialReply(t *testing.T) {
	p := &partialProvider{next: make(chan []providers.Message, 1), tail: "保留最后一个片段。", produced: make(chan struct{})}
	f, _, _ := fullStackChatWithConfig(t, p, func(c *config.Config) {
		c.Channels["pico"].Settings = config.RawNode(`{"streaming":{"enabled":true,"throttle_seconds":60,"min_growth_chars":80}}`)
	})
	s := f.pane.store
	if _, err := s.SendMessage("开始检查"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.produced:
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not emit both chunks")
	}
	f.wait(t, func() bool {
		snap := f.pane.snapshot
		return snap.Typing && len(snap.Messages) == 2 && snap.Messages[1].Text == firstChunk
	})
	f.Advance(time.Second)
	if !f.HasText(firstChunk) {
		t.Fatalf("missing streamed reply: %q", f.Texts())
	}
	if r := <-s.StopTurn(s.Snapshot().CurrentTurnID); r.Err != nil {
		t.Fatal(r.Err)
	}
	partial := firstChunk + p.tail
	f.wait(t, func() bool {
		snap := f.pane.snapshot
		return !snap.Typing && len(snap.Messages) == 2 && snap.Messages[1].Stopped && snap.Messages[1].Text == partial
	})
	reopenTurn(t, f)
	if !f.HasText(partial) || f.HasText("你停止了这次回复") || f.HasText("The user stopped") {
		t.Fatalf("missing stopped text: %q", f.Texts())
	}
	if _, err := s.SendMessage(redirect); err != nil {
		t.Fatal(err)
	}
	select {
	case ms := <-p.next:
		count := 0
		for _, m := range ms {
			if m.Role == "assistant" && strings.Contains(m.Content, partial) && strings.Contains(m.Content, "user stopped") {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("partial reply recalled %d times", count)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no follow-up")
	}
}

func TestStopThenImmediateSend(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	wrap := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/stop") {
				close(entered)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
	p := &partialProvider{next: make(chan []providers.Message, 1)}
	f, _, _ := fullStackChatWithHTTP(t, p, nil, wrap)
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	if _, err := f.pane.store.SendMessage("开始检查"); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool { return f.pane.snapshot.Typing && len(f.pane.snapshot.Messages) == 2 })
	f.click(t, "消息")
	f.Type(redirect)
	f.Frame()
	f.click(t, "停止输出")
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("stop request not received")
	}
	f.Key(0, ui.KeyEnter)
	f.Frame()
	rows := f.pane.store.Snapshot().Messages
	if len(rows) != 3 || rows[2].Text != redirect || !rows[2].Queued {
		t.Fatalf("new direction was not queued behind stop: %q", f.Texts())
	}
	unblock()
	select {
	case ms := <-p.next:
		if len(ms) < 2 || !strings.Contains(ms[len(ms)-1].Content, redirect) || !strings.Contains(ms[len(ms)-2].Content, "user stopped") {
			t.Fatal("follow-up did not see the stopped turn")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("lost the new direction")
	}
	f.wait(t, func() bool {
		snap := f.pane.snapshot
		return !snap.Typing && len(snap.Messages) == 4 && snap.Messages[3].Done && snap.Messages[3].Text == "继续处理。"
	})
	f.Advance(time.Second)
	if !f.HasText("继续处理。") {
		t.Fatalf("follow-up not displayed: %q", f.Texts())
	}
	reopenTurn(t, f)
	if !f.HasText(redirect) || !f.HasText("继续处理。") {
		t.Fatalf("follow-up disappeared: %q", f.Texts())
	}
}

type thoughtOnlyProvider struct{ partialProvider }

func (*thoughtOnlyProvider) ChatStreamEvents(ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition,
	_ string, _ map[string]any, chunk func(providers.StreamChunk),
) (*providers.LLMResponse, error) {
	chunk(providers.StreamChunk{ReasoningContent: "已检查输入。"})
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestStopPreservesVisibleThoughtBeforeBody(t *testing.T) {
	f, _, _ := newFullStackChat(t, &thoughtOnlyProvider{})
	s := f.pane.store
	if _, err := s.SendMessage("检查输入"); err != nil {
		t.Fatal(err)
	}
	visible := func() bool {
		ms := f.pane.snapshot.Messages
		return len(ms) == 2 && ms[1].Kind == "thought" && ms[1].Text == "已检查输入。"
	}
	f.wait(t, visible)
	if r := <-s.StopTurn(s.Snapshot().CurrentTurnID); r.Err != nil {
		t.Fatal(r.Err)
	}
	reopenTurn(t, f)
	if !visible() || !f.pane.snapshot.Messages[1].Stopped || f.HasText("你停止了这次回复") {
		t.Fatalf("lost stopped thought on reopen: %q", f.Texts())
	}
}

func TestReconnectPreservesUncommittedStream(t *testing.T) {
	for _, kind := range []string{"answer", "thought"} {
		t.Run(kind, func(t *testing.T) {
			var f *harness
			if kind == "thought" {
				f, _, _ = newFullStackChat(t, &thoughtOnlyProvider{})
			} else {
				f, _, _ = newFullStackChat(t, &partialProvider{})
			}
			s := f.pane.store
			id, err := s.SendMessage("正在执行的请求")
			if err != nil {
				t.Fatal(err)
			}
			f.wait(t, func() bool {
				a := s.Snapshot()
				return a.ChatConnected && a.Typing && len(a.Messages) == 2 && a.Messages[1].Text != "" && !a.HistoryBusy
			})
			before := s.Snapshot()
			s.ReconnectAll()
			f.wait(t, func() bool {
				a := s.Snapshot()
				return a.ChatConnected && !a.HistoryBusy && !a.HistoryFailed && a.Typing && a.CurrentTurnID == id && a.ActiveSession.Key != ""
			})
			after := s.Snapshot()
			if len(after.Messages) != 2 || after.Messages[1].Text != before.Messages[1].Text {
				t.Errorf("lost in-flight %s: before %d rows (%q), after %d rows, active=%t waiting=%t", kind, len(before.Messages), before.Messages[1].Text, len(after.Messages), after.Typing, after.WaitingForReply)
			}
			// Switching discards the old conversation object. The provider
			// is paused, so only a Gateway snapshot can restore this text.
			reopenTurn(t, f)
			f.wait(t, func() bool {
				a := s.Snapshot()
				return a.Typing && a.CurrentTurnID == id && len(a.Messages) == 2 &&
					a.Messages[1].ID == before.Messages[1].ID && a.Messages[1].Text == before.Messages[1].Text
			})
			if r := <-s.StopTurn(id); r.Err != nil {
				t.Fatal(r.Err)
			}
			reopenTurn(t, f)
			got := s.Snapshot()
			if len(got.Messages) < 2 || !strings.Contains(got.Messages[1].Text, before.Messages[1].Text) {
				t.Errorf("stopped journal also lost %s", kind)
			}
		})
	}
}

func TestStopCommandIsNotRestoredAsPendingInput(t *testing.T) {
	f, _, _ := newFullStackChat(t, &partialProvider{})
	s := f.pane.store
	if _, err := s.SendMessage("开始检查"); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool {
		a := s.Snapshot()
		return a.Typing && len(a.Messages) == 2 && a.Messages[0].Done && a.Messages[1].Text == firstChunk
	})
	id, err := s.SendMessage("/stop")
	if err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool {
		snap := s.Snapshot()
		for _, row := range snap.Messages {
			if row.TurnID == id && row.Kind == "assistant" && row.Text != "" {
				return !snap.Typing
			}
		}
		return false
	})
	reopenTurn(t, f)
	for _, row := range s.Snapshot().Messages {
		if row.ID == id || row.Text == "/stop" {
			t.Fatal("restored a completed control as a pending chat message")
		}
	}
}

type backgroundProvider struct {
	partialProvider
	ready, resume chan struct{}
	stage         string
}

func (p *backgroundProvider) ChatStream(ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition,
	_ string, _ map[string]any, chunk func(string),
) (*providers.LLMResponse, error) {
	if p.stage != "before" {
		chunk(firstChunk)
	}
	close(p.ready)
	select {
	case <-p.resume:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	answer := firstChunk + "已完成。"
	if p.stage != "final" {
		chunk(answer)
	}
	return &providers.LLMResponse{Content: answer}, nil
}

func TestBackgroundGenerationCommitsOneSuccessfulAnswer(t *testing.T) {
	for _, stage := range []string{"before", "during", "final"} {
		t.Run(stage, func(t *testing.T) {
			p := &backgroundProvider{ready: make(chan struct{}), resume: make(chan struct{}), stage: stage}
			f, _, al := fullStackChatWithConfig(t, p, func(c *config.Config) {
				c.Channels["pico"].Settings = config.RawNode(`{"streaming":{"enabled":true,"throttle_seconds":0,"min_growth_chars":1}}`)
			})
			s := f.pane.store
			sub, ends, err := al.RuntimeEventBus().Channel().OfKind(events.KindAgentTurnEnd).
				SubscribeChan(t.Context(), events.SubscribeOptions{Name: "background", Buffer: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer sub.Close()
			id, err := s.SendMessage("在后台继续回答")
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-p.ready:
			case <-time.After(5 * time.Second):
				t.Fatal("stream did not start")
			}
			f.wait(t, func() bool {
				snap := s.Snapshot()
				return snap.CurrentTurnID == id && snap.Typing && len(snap.Messages) > 0 && snap.Messages[0].Done &&
					(stage == "before" || len(snap.Messages) == 2 && snap.Messages[1].Text == firstChunk)
			})
			gateway, _ := s.ActiveSession()
			if err := s.NewChat(gateway); err != nil {
				t.Fatal(err)
			}
			f.wait(t, func() bool { return s.Snapshot().ChatConnected && len(s.Snapshot().Messages) == 0 })
			close(p.resume)
			select {
			case <-ends:
			case <-time.After(5 * time.Second):
				t.Fatal("background turn did not finish")
			}
			if err := s.OpenMainChat(gateway); err != nil {
				t.Fatal(err)
			}
			f.wait(t, func() bool {
				snap := s.Snapshot()
				return snap.ChatConnected && !snap.ChatLoading && !snap.Typing && len(snap.Messages) > 0
			})
			snap := s.Snapshot()
			if snap.Turns[id].Status != protocol.TurnCompleted || len(snap.Messages) != 2 ||
				snap.Messages[1].Text != firstChunk+"已完成。" {
				t.Fatalf("background generation changed the result: %v %q", snap.Turns[id], f.Texts())
			}
		})
	}
}

func TestSteeringUsesOriginatingJournalID(t *testing.T) {
	for _, wireID := range []string{"external-client", "msg-standard", "external:client"} {
		t.Run("source="+wireID, func(t *testing.T) {
			p := &redirectProvider{afterRead: make(chan struct{}, 1), release: make(chan struct{}), injected: make(chan struct{}, 1), next: make(chan []providers.Message, 1)}
			f, local, al := newFullStackChat(t, p)
			dir := al.GetConfig().WorkspacePath()
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "guide.txt"), []byte("ok"), 0600); err != nil {
				t.Fatal(err)
			}
			ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(local.URL, "http")+"/pico/ws?session_id=main", http.Header{"Authorization": []string{"Bearer " + local.Token}})
			if err != nil {
				t.Fatal(err)
			}
			defer ws.Close()
			if err := ws.WriteJSON(protocol.MustStreamFrame(protocol.FrameClientHello, "", "", protocol.ClientHelloPayload{ProtocolVersion: protocol.StreamProtocolVersion, Capabilities: protocol.WebClientCapabilities()})); err != nil {
				t.Fatal(err)
			}
			input, err := protocol.NewRunInput(
				"main",
				"run-"+wireID,
				protocol.UserInput{ClientMessageID: wireID, Content: "帮我查文档"},
			)
			if err != nil {
				t.Fatal(err)
			}
			if err := ws.WriteJSON(input); err != nil {
				t.Fatal(err)
			}
			select {
			case <-p.afterRead:
			case <-time.After(5 * time.Second):
				t.Fatal("no tool completion")
			}
			s := f.pane.store
			f.wait(t, func() bool { return s.Snapshot().Typing })
			root := s.Snapshot().CurrentTurnID
			sub, ready, err := al.RuntimeEventBus().Channel().OfKind(events.KindAgentInterruptReceived).SubscribeChan(t.Context(), events.SubscribeOptions{Name: "scope-review", Buffer: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer sub.Close()
			follow, err := s.SendMessage(guidance)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-ready:
			case <-time.After(5 * time.Second):
				t.Fatal("steer not admitted")
			}
			close(p.release)
			select {
			case <-p.injected:
			case <-time.After(5 * time.Second):
				t.Fatal("no steering")
			}
			getID := func() string {
				for _, m := range s.Snapshot().Messages {
					if m.ID == follow && m.Steered {
						return m.TurnID
					}
				}
				return ""
			}
			f.wait(t, func() bool { return getID() != "" })
			live := getID()
			if r := <-s.StopTurn(root); r.Err != nil {
				t.Fatal(r.Err)
			}
			reopenTurn(t, f)
			stored := getID()
			if live != root || stored != root {
				t.Fatalf("wire=%q typing=%q live=%q replay=%q", wireID, root, live, stored)
			}
		})
	}
}
