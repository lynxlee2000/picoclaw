package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
	"github.com/sipeed/picoclaw/app/internal/ui/stage"
	"github.com/sipeed/picoclaw/pkg/channels/pico"
	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/memory"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

type genScript struct {
	messageProvider
	received          *atomic.Int64
	tool, first, next string
	release           chan struct{}
	inputs            chan string
}

func (p *genScript) ChatStream(ctx context.Context, m []providers.Message, t []providers.ToolDefinition, s string, o map[string]any, _ func(string)) (*providers.LLMResponse, error) {
	return p.ChatStreamEvents(ctx, m, t, s, o, func(providers.StreamChunk) {})
}

func (p *genScript) ChatStreamEvents(ctx context.Context, m []providers.Message, t []providers.ToolDefinition, _ string, _ map[string]any, emit func(providers.StreamChunk)) (*providers.LLMResponse, error) {
	last := m[len(m)-1]
	if last.Role == "tool" {
		return &providers.LLMResponse{Content: "Finished " + last.ToolCallID}, nil
	}
	select {
	case p.inputs <- last.Content:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	raw, id := p.first, "initial"
	if strings.Contains(last.Content, "[GenUI]") {
		raw, id = p.next, "updated"
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return nil, err
	}
	for _, def := range t {
		if def.Function.Name != p.tool {
			continue
		}
		emit(providers.StreamChunk{ToolCallDeltas: []providers.ToolCallDelta{{ID: id, Name: p.tool, ArgumentsDelta: raw[:len(raw)-1]}}})
		if id == "initial" {
			select {
			case <-p.release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		emit(providers.StreamChunk{ToolCallDeltas: []providers.ToolCallDelta{{ArgumentsDelta: "}"}}})
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{ID: id, Type: "function", Name: p.tool, Arguments: args, Function: &providers.FunctionCall{Name: p.tool, Arguments: raw}}}}, nil
	}
	return nil, fmt.Errorf("missing tool %s", p.tool)
}

func (p *genScript) start(t *testing.T, preview string) *harness {
	p.release = make(chan struct{}, 1)
	p.inputs = make(chan string, 8)
	f, local, _ := newFullStackChat(t, p)
	p.received = local.Received
	t.Cleanup(func() { close(p.release) })
	if _, err := f.pane.store.SendMessage("Create demo"); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool {
		for _, m := range f.pane.snapshot.Messages {
			if m.GenUIStreaming && f.HasText(preview) {
				return true
			}
		}
		return false
	})
	p.input(t)
	p.release <- struct{}{}
	return f
}

func committedDemo(t *testing.T, f *harness, rev uint64) genui.Item {
	t.Helper()
	var item genui.Item
	f.wait(t, func() bool {
		n := 0
		for _, m := range f.pane.snapshot.Messages {
			if m.GenUIStreaming {
				return false
			}
			if m.GenUIItem != nil {
				n++
				item = *m.GenUIItem
			}
		}
		return n == 1 && item.Revision == rev && !f.pane.snapshot.Typing
	})
	f.Advance(time.Second)
	return item
}

func stageLayout(t *testing.T, f *harness, w, h int, open, want string) {
	t.Helper()
	st := shell.New()
	ctrl := stage.New(f.pane.store)
	slots := shell.WithChat(st, f.pane)
	slots.Stage = ctrl
	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, st, slots) }, w, h)
	tt.SetLocale("zh-Hans")
	tt.Advance(time.Second)
	if w < 500 {
		tt.UsePointer(ui.PointerTouch, 1)
	}
	if open != "" {
		if err := tt.Click(open); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if ctrl.ActiveID() == "" || !tt.HasText("关闭") || !tt.HasText(want) || st.SheetOpen != (w < 1024) || st.RightOpen != (w >= 1024) {
		t.Fatalf("stage %d: right=%v sheet=%v texts=%v", w, st.RightOpen, st.SheetOpen, tt.Texts())
	}
	if err := tt.Click("全屏"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if st.SheetOpen || st.RightOpen || !tt.HasText("退出全屏") || !tt.HasText(want) {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ctrl.ActiveID() != "" {
		t.Fatal("fullscreen stage did not close")
	}
}

func TestGenUIE2ECard(t *testing.T) {
	p := &genScript{tool: "render_card", first: `{"id":"demo","fallback_text":"counter","card":{"data":{"n":0,"items":[0,1]},"root":{"type":"Stack","children":[
 {"type":"Text","props":{"text":"Counter"}},
 {"type":"Stepper","props":{"path":"/n","min":0,"max":1},"checks":[{"condition":{"$":"/n > 0"},"message":"Increase first"}]},
 {"type":"Text","visible":{"$":"/n > 0"},"props":{"text":"Total {{/n * 2}}"}},
 {"type":"Text","each":"/items","filter":{"$":"@item == /n"},"props":{"text":"Row {{@item}}"}},
 {"type":"Button","props":{"text":"Save"},"action":{"type":"submit","event":"save","validate":true,"payload":{"n":{"@":"/n"}}}}
 ]}}}`, next: `{"id":"demo","fallback_text":"saved","mode":"patch","patches":[{"path":"/n","value":5}]}`}
	f := p.start(t, "Counter")
	i := committedDemo(t, f, 1)
	for _, size := range [][2]int{{1040, 720}, {760, 530}, {375, 740}} {
		stageLayout(t, f, size[0], size[1], "↗", "Counter")
	}
	f.Frame()
	before := p.received.Load()
	f.click(t, "Save")
	if !f.HasText("Increase first") || !f.HasText("Row 0") || f.HasText("Total 2") {
		t.Fatal(f.Texts())
	}
	f.click(t, "+")
	if !f.HasText("Total 2") || !f.HasText("Row 1") || f.HasText("Row 0") || len(p.inputs) != 0 || before == 0 || p.received.Load() != before {
		t.Fatal(f.Texts())
	}
	f.click(t, "Save")
	updated := committedDemo(t, f, 2)
	if p.received.Load() != before+1 || updated.InstanceID != i.InstanceID || !f.HasText("Total 10") || !strings.Contains(p.input(t), `"n":1`) {
		t.Fatal(f.Texts())
	}
	if _, err := f.pane.store.SendGenUIEvent(genui.ClientEvent{ID: i.ID, InstanceID: i.InstanceID, Kind: i.Kind, Revision: 1, Name: "save"}); !errors.Is(err, genui.ErrStaleAction) {
		t.Fatal(err)
	}
	reopenTurn(t, f)
	if committedDemo(t, f, 2).InstanceID != i.InstanceID || !f.HasText("Total 10") {
		t.Fatal(f.Texts())
	}
}

func TestGenUIE2ECanvas(t *testing.T) {
	for kind, src := range map[string]string{"html": "<h1>Hello</h1>", "svg": "<svg><text>Hello</text></svg>", "mermaid": "graph TD; A-->Hello"} {
		t.Run(kind, func(t *testing.T) {
			p := &genScript{tool: "render_canvas", first: fmt.Sprintf(`{"id":"demo","title":"Diagram","kind":%q,"interactive":true,"fallback_text":"diagram","source":%q}`, kind, src), next: `{"id":"demo","fallback_text":"updated","edits":[{"old_text":"Hello","new_text":"World"}]}`}
			f := p.start(t, "正在构建画布…")
			i := committedDemo(t, f, 1)
			if i.Canvas.Source != src || string(i.Canvas.Kind) != kind {
				t.Fatal(i)
			}
			// Canvas renders inline in chat without hijacking the right Stage sidebar.
			if active, _ := f.pane.store.StageItem(); active.InstanceID != "" {
				t.Fatalf("unexpected auto-opened stage: %+v", active)
			}
			stageLayout(t, f, 1040, 720, "在舞台打开", src)
			stageLayout(t, f, 760, 530, "在舞台打开", src)
			stageLayout(t, f, 375, 740, "在舞台打开", src)
			if kind != "html" {
				return
			}
			if _, err := f.pane.store.SendGenUIEvent(genui.ClientEvent{ID: i.ID, InstanceID: i.InstanceID, Kind: i.Kind, Revision: 1, Name: "edit"}); err != nil {
				t.Fatal(err)
			}
			v := committedDemo(t, f, 2)
			if len(v.History) != 1 || v.History[0].Canvas.Source != src || v.Canvas.Source != "<h1>World</h1>" {
				t.Fatal(v)
			}
			for _, r := range []uint64{1, 0} {
				f.pane.store.OpenStage(i.InstanceID, r)
				want := v.Canvas.Source
				if r == 1 {
					want = src
				}
				stageLayout(t, f, 1040, 720, "", want)
			}
		})
	}
}

func (p *genScript) input(t *testing.T) string {
	t.Helper()
	select {
	case input := <-p.inputs:
		return input
	default:
		t.Fatal("missing provider input")
		return ""
	}
}

func TestGenUIE2ELegacyJournal(t *testing.T) {
	f, _, al := newFullStackChat(t, &messageProvider{})
	key, scope, err := al.SessionFor(pico.SessionMessage("main", ""))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(al.GetRegistry().GetDefaultAgent().Workspace, "sessions")
	db, err := memory.NewJSONLStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	path := filepath.Join(dir, memory.SessionFileBase(key)+".jsonl")
	for _, role := range []string{"user", "assistant"} {
		if err := db.AddMessage(ctx, key, role, "kept-"+role); err != nil {
			t.Fatal(err)
		}
		file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = fmt.Fprintln(file, `{"role":"assistant","delivery":{"epoch":"old"},"content":"discarded"}`)
		if e := file.Close(); e != nil || err != nil {
			t.Fatal(e, err)
		}
	}
	card := &genui.CardDoc{Root: genui.Node{Type: "Text", Props: map[string]any{"text": "Restored card"}}}
	if _, err = db.Present(ctx, key, scope, &transcript.Output{Text: "fallback", CreatedAt: time.Now(), Operations: []genui.Op{{ID: "restored", Kind: genui.OpUpsertCard, Card: card}}}); err != nil {
		t.Fatal(err)
	}
	reopenTurn(t, f)
	committedDemo(t, f, 1)
	for _, want := range []string{"kept-user", "kept-assistant", "Restored card"} {
		if !f.HasText(want) || f.HasText("discarded") {
			t.Fatal(f.Texts())
		}
	}
	if err = db.Compact(ctx, key); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), `"delivery"`) {
		t.Fatal(err, string(raw))
	}
	reopenTurn(t, f)
	committedDemo(t, f, 1)
	if !f.HasText("kept-user") || !f.HasText("kept-assistant") || !f.HasText("Restored card") {
		t.Fatal(f.Texts())
	}
}
