package stage

import (
	"context"
	"encoding/json"

	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/testgateway"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type bridgeModel struct{ events chan string }

func (*bridgeModel) GetDefaultModel() string { return "bridge-test" }
func (p *bridgeModel) Chat(ctx context.Context, m []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	last := m[len(m)-1]
	if last.Role == "tool" {
		return &providers.LLMResponse{Content: "Done"}, nil
	}
	id, raw := "first", `{"text":"Demo","messages":[{"version":"1.0","createSurface":{"catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","surfaceId":"demo","components":[{"id":"root","component":"Column","children":["web","submit"]},{"id":"web","component":"Html","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","source":"<b>one</b>"},{"id":"submit","component":"Button","child":"label","action":{"event":{"name":"apply","context":{"value":7}}}},{"id":"label","component":"Text","text":"Apply"}]}}]}`
	if strings.Contains(last.Content, "[A2UI]") {
		select {
		case p.events <- last.Content:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		id, raw = "edit", `{"text":"Updated","messages":[{"version":"1.0","updateComponents":{"surfaceId":"demo","components":[{"id":"web","component":"Html","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","source":"<b>two</b>"}]}}]}`
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return nil, err
	}
	return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{ID: id, Type: "function", Name: "render_a2ui", Arguments: args, Function: &providers.FunctionCall{Name: "render_a2ui", Arguments: raw}}}}, nil
}

// Substitute only the native WebView's page identity. The controller's real
// send callback must traverse the client, Pico socket, agent and journal.
func TestA2UIE2EWebResource(t *testing.T) {
	model := &bridgeModel{events: make(chan string, 1)}
	local, _ := testgateway.Start(t, model, nil, nil)
	s := store.NewAppStore(t.Context(), nil, local)
	t.Cleanup(s.Close)
	changed := make(chan struct{}, 1)
	s.Notify = func(store.Change) {
		select {
		case changed <- struct{}{}:
		default:
		}
	}
	wait := func(ready func() bool) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for !ready() {
			select {
			case <-changed:
			case <-deadline:
				t.Fatal("gateway did not publish expected state")
			}
		}
	}
	r := <-s.ConnectLocal()
	if r.Err != nil {
		t.Fatal(r.Err)
	}
	if err := s.OpenMainChat(r.Value.ID); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { v := s.Snapshot(); return v.ChatConnected && !v.ChatLoading })
	if _, err := s.SendMessage("Build demo"); err != nil {
		t.Fatal(err)
	}
	latest := func() *a2ui.Surface {
		for _, m := range s.Snapshot().Messages {
			if m.Surface != nil {
				return m.Surface
			}
		}
		return nil
	}
	wait(func() bool { return latest() != nil && !s.Snapshot().Typing })
	i := latest()
	if s.StageItem() != nil {
		t.Fatal("unexpected auto open")
	}
	ctrl := New(s)
	page := new(mygo.Page)
	p := &ctrl.Protocol
	first := p.put(document{kind: "Html", page: page, source: resourceText(i.Components()[1])})
	if body := request(t, p, first, "resource", "", 200); !strings.HasSuffix(body, "<b>one</b>") || !strings.Contains(body, "color-scheme:light") {
		t.Fatal("first")
	}
	request(t, p, first, "tool", "{}", 403)
	if _, e := s.SendAction(client.Action{Revision: i.Revision, SurfaceID: i.SurfaceID, Source: "submit", Name: "apply", Context: map[string]any{"value": 7}}); e != nil {
		t.Fatal(e)
	}
	wait(func() bool { return latest() != nil && latest().Revision != i.Revision && !s.Snapshot().Typing })
	select {
	case msg := <-model.events:
		if !strings.Contains(msg, `event="apply"`) || !strings.Contains(msg, `"value":7`) {
			t.Fatal(msg)
		}
	default:
		t.Fatal("missing agent input")
	}
	next := p.put(document{kind: "Html", page: page, source: resourceText(latest().Components()[1])})
	request(t, p, first, "resource", "", 403)
	if body := request(t, p, next, "resource", "", 200); !strings.HasSuffix(body, "<b>two</b>") || !strings.Contains(body, "color-scheme:light") {
		t.Fatal("second")
	}

	if len(latest().Versions) != 1 || latest().Versions[0].Revision != i.Revision {
		t.Fatal("missing previous checkpoint")
	}
	s.OpenStage("demo")
	full := false
	tt := ui.NewTester(func(c *ui.Context) { ctrl.View(c, theme.Palette{}, &full, ctrl.Close) }, 375, 580)
	tt.Frame()
	if e := tt.Click("Previous revision"); e != nil {
		t.Fatal(e, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("<b>one</b>") || !tt.HasText("Earlier revision (read only)") || tt.HasText("Fix with AI") {
		t.Fatal(tt.Texts())
	}
	if button, ok := tt.AccessByRole(ui.RoleButton, "Apply"); !ok || !button.Disabled {
		t.Fatal("historical button enabled", button)
	}
	if e := tt.Click("Next revision"); e != nil {
		t.Fatal(e)
	}
	tt.Frame()
	if tt.HasText("Fix with AI") || tt.HasText("<b>one</b>") || !tt.HasText("Apply") {
		t.Fatal(tt.Texts())
	}
}
