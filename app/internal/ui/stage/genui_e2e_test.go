package stage

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/testgateway"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type bridgeModel struct{ events chan string }

func (*bridgeModel) GetDefaultModel() string { return "bridge-test" }
func (p *bridgeModel) Chat(ctx context.Context, m []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	last := m[len(m)-1]
	if last.Role == "tool" {
		return &providers.LLMResponse{Content: "Done"}, nil
	}
	id, raw := "first", `{"id":"demo","kind":"html","title":"Demo","source":"<b>one</b>","interactive":true,"fallback_text":"one"}`
	if strings.Contains(last.Content, "[GenUI]") {
		select {
		case p.events <- last.Content:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		id, raw = "edit", `{"id":"demo","edits":[{"old_text":"one","new_text":"two"}],"fallback_text":"two"}`
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return nil, err
	}
	return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{ID: id, Type: "function", Name: "render_canvas", Arguments: args, Function: &providers.FunctionCall{Name: "render_canvas", Arguments: raw}}}}, nil
}

// Substitute only the native WebView's page identity. The controller's real
// send callback must traverse the client, Pico socket, agent and journal.
func TestGenUIE2EBridge(t *testing.T) {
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
	latestItem := func() (genui.Item, bool) {
		for _, m := range s.Snapshot().Messages {
			if m.GenUIItem != nil && m.GenUIItem.Canvas != nil {
				return *m.GenUIItem, true
			}
		}
		return genui.Item{}, false
	}
	wait(func() bool { i, ok := latestItem(); return ok && i.Revision == 1 && !s.Snapshot().Typing })
	if st, _ := s.StageItem(); st.InstanceID != "" {
		t.Fatalf("canvas should render inline without auto-opening stage sidebar, got %+v", st)
	}
	ctrl := New(s)
	page := new(mygo.Page)
	i, _ := latestItem()
	th, pal := theme.Build(false)
	p := &ctrl.Protocol
	p.set(document{item: i, page: page, theme: colors(th, pal), inline: true})
	request := func(method, path, body string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		p.serve(w, httptest.NewRequest(method, "canvas://"+i.InstanceID+path, strings.NewReader(body)), page)
		if w.Code != status || w.Header().Get("Content-Security-Policy") != csp {
			t.Fatal(path, w.Code)
		}
		return w.Body.String()
	}
	first := p.current()
	if !strings.HasSuffix(request("GET", first.path(), "", 200), "<b>one</b>") {
		t.Fatal("v1")
	}
	light := request("GET", "/_pico/base.css", "", 200)
	th, pal = theme.Build(true)
	first.theme = colors(th, pal)
	p.set(first)
	if !strings.Contains(request("GET", "/_pico/base.css", "", 200), "--bg:"+first.theme.Vars["--bg"]+";") || strings.Contains(light, "--bg:"+first.theme.Vars["--bg"]+";") {
		t.Fatal("theme")
	}
	event := `{"token":"` + first.token + `","name":"apply","payload":{"value":7}}`
	request("POST", "/_pico/action", event, 204)
	wait(func() bool { i, ok := latestItem(); return ok && i.Revision == 2 && !s.Snapshot().Typing })
	select {
	case msg := <-model.events:
		if !strings.Contains(msg, `event="apply"`) || !strings.Contains(msg, `"value":7`) {
			t.Fatal(msg)
		}
	default:
		t.Fatal("missing agent input")
	}
	latest, _ := latestItem()
	if len(latest.History) != 1 {
		t.Fatal("missing revision")
	}
	for _, rev := range []uint64{2, 1, 2} {
		v := latest
		want := "<b>two</b>"
		if rev == 1 {
			v.Revision = 1
			v.Canvas = &latest.History[0].Canvas
			want = "<b>one</b>"
		}
		p.set(document{item: v, page: page, theme: first.theme})
		if !strings.HasSuffix(request("GET", p.current().path(), "", 200), want) {
			t.Fatal(rev)
		}
		request("POST", "/_pico/action", event, 403)
	}
}
