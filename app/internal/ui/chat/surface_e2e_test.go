package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
	"github.com/sipeed/picoclaw/app/internal/ui/stage"
	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type genScript struct {
	messageProvider
	received          *atomic.Int64
	tool, first, next string
	narration         string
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
	if strings.Contains(last.Content, "[A2UI]") {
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
		return &providers.LLMResponse{Content: p.narration, ToolCalls: []providers.ToolCall{{ID: id, Type: "function", Name: p.tool, Arguments: args, Function: &providers.FunctionCall{Name: p.tool, Arguments: raw}}}}, nil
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
	select {
	case <-p.inputs:
	case <-time.After(10 * time.Second):
		t.Fatal("missing input")
	}
	for _, m := range f.pane.snapshot.Messages {
		if m.Surface != nil {
			t.Fatal("incomplete tool arguments rendered before validation")
		}
	}
	p.release <- struct{}{}
	return f
}
func committedDemo(t *testing.T, f *harness, after string) a2ui.Surface {
	t.Helper()
	var item a2ui.Surface
	f.wait(t, func() bool {
		count := 0
		for _, m := range f.pane.snapshot.Messages {
			if m.Surface != nil {
				count++
				item = *m.Surface
			}
		}
		return count == 1 && item.Revision != after && !f.pane.snapshot.Typing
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

func TestA2UIE2EForm(t *testing.T) {
	p := &genScript{tool: "render_a2ui", first: `{"text":"counter","messages":[{"version":"1.0","createSurface":{"catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","surfaceId":"demo","dataModel":{"n":0},"components":[
 {"id":"root","component":"Column","children":["heading","n","row","save"]},
 {"id":"heading","component":"Text","text":"Counter"},
 {"id":"n","component":"Stepper","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","value":{"@path":"/n"},"min":0,"max":10},
 {"id":"row","component":"Text","text":{"@call":"formatString","args":{"value":"Row ${/n}"}}},
 {"id":"save","component":"Button","child":"label","@checks":[{"condition":{"@call":"numeric","args":{"value":{"@path":"/n"},"min":1}},"message":"Increase first"}],"action":{"event":{"name":"save","context":{"n":{"@path":"/n"}}}}},
 {"id":"label","component":"Text","text":"Save"}]}}]}`, next: `{"text":"saved","messages":[{"version":"1.0","updateDataModel":{"surfaceId":"demo","path":"/n","value":5}}]}`}
	f := p.start(t, "Counter")
	i := committedDemo(t, f, "")
	for _, size := range [][2]int{{1040, 720}, {760, 530}, {375, 740}} {
		stageLayout(t, f, size[0], size[1], "在舞台打开", "Counter")
	}
	f.Frame()
	before := p.received.Load()
	f.click(t, "Save")
	if !f.HasText("Increase first") || !f.HasText("Row 0") {
		t.Fatal(f.Texts())
	}
	f.click(t, "+")
	if !f.HasText("Row 1") || f.HasText("Row 0") || len(p.inputs) != 0 || before == 0 || p.received.Load() != before {
		t.Fatal(f.Texts())
	}
	f.click(t, "Save")
	updated := committedDemo(t, f, i.Revision)
	if p.received.Load() != before+1 || updated.SurfaceID != i.SurfaceID || !f.HasText("Row 5") || !strings.Contains(p.input(t), `"n":1`) {
		t.Fatal(f.Texts())
	}
	if _, err := f.pane.store.SendAction(client.Action{SurfaceID: i.SurfaceID, Source: "save", Revision: i.Revision, Name: "save"}); !errors.Is(err, store.ErrStaleAction) {
		t.Fatal(err)
	}
	reopenTurn(t, f)
	if committedDemo(t, f, "").SurfaceID != i.SurfaceID || !f.HasText("Row 5") {
		t.Fatal(f.Texts())
	}
}
func TestA2UIE2EWebComponents(t *testing.T) {
	for kind, src := range map[string]string{"Html": "<h1>Hello</h1>", "SVG": "<svg><text>Hello</text></svg>", "Mermaid": "graph TD; A-->Hello"} {
		t.Run(kind, func(t *testing.T) {
			p := &genScript{tool: "render_a2ui", first: fmt.Sprintf(`{"text":"Diagram","messages":[{"version":"1.0","createSurface":{"catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","surfaceId":"demo","components":[{"id":"root","component":"Column","children":["title","view"]},{"id":"title","component":"Text","text":"Diagram"},{"id":"view","component":%q,"@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","source":%q}]}}]}`, kind, src)}
			f := p.start(t, "Diagram")
			item := committedDemo(t, f, "")
			if item.Components()[2]["source"] != src || item.Components()[2]["component"] != kind || f.pane.store.StageItem() != nil {
				t.Fatal(item)
			}
			for _, size := range [][2]int{{1040, 720}, {760, 530}, {375, 740}} {
				stageLayout(t, f, size[0], size[1], "在舞台打开", "Diagram")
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
