package chat

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/gorilla/websocket"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/composer"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type testLocal string

const historyUploadID = "74743deb-1eb0-49c6-9daf-376bc2e599c3"
const historyImageID = "00eae83b-be17-4c95-a1c9-06fa8163195c"
const historyReport = "历史会话里的附件全文。\n保留原样。\n"

func (testLocal) LocalAvailable() bool { return true }
func (url testLocal) ConnectLocal(context.Context, string) (*client.GatewayClient, error) {
	return client.New(string(url), "test-device")
}

type harness struct {
	*ui.Tester
	mux      *http.ServeMux
	pane     *Pane
	endpoint string
	updates  chan func()
	sent     chan protocol.PicoFrame
	reject   chan string
}

func newHarness(t *testing.T, w, h int, local bool) *harness {
	t.Helper()
	f := testGateway(t)
	f.start(t, w, h, local, nil)
	return f
}

func testGateway(t *testing.T, sessions ...protocol.SessionSummary) *harness {
	t.Helper()
	f := &harness{updates: make(chan func(), 100), sent: make(chan protocol.PicoFrame, 8), reject: make(chan string, 1)}
	mux := http.NewServeMux()
	f.mux = mux
	mux.HandleFunc("/v1/info", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "remote", OwnerName: "Studio"})
	})
	mux.HandleFunc("/v1/pairing/exchange", func(w http.ResponseWriter, r *http.Request) {
		var req protocol.PairingRequest
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Code != "123456" {
			http.Error(w, "invalid code", http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(protocol.PairingResult{Token: "test-device", GatewayInfo: protocol.GatewayInfo{GatewayID: "remote", OwnerName: "Studio"}})
	})
	mux.HandleFunc("/v1/workspace/files", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]string{"AGENTS.md", "memory/周报.md", "memory/AGENTS.md", "../out", "memory/周报.md"})
	})
	mux.HandleFunc("/v1/skills", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]client.Skill{{Name: "summarize", Description: "总结文件"}, {Name: "review", Description: "审查代码"}, {Name: "off"}})
	})
	mux.HandleFunc("/v1/commands", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]protocol.SlashCommand{{Command: "/help", Description: "Show commands"}, {Command: "/use", ArgHint: "<skill> [message]"}})
	})
	if sessions == nil {
		sessions = []protocol.SessionSummary{}
	}
	mux.HandleFunc("/v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(sessions)
	})
	for _, url := range []string{"/v1/feed", "/v1/approvals"} {
		mux.HandleFunc(url, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("[]")) })
	}
	var failedOnce atomic.Bool
	mux.HandleFunc("/v1/sessions/retry", func(w http.ResponseWriter, r *http.Request) {
		if !failedOnce.Swap(true) {
			http.Error(w, "temporary failure", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"channel":"pico","messages":[{"role":"user","content":"恢复的历史消息"}]}`))
	})
	mux.HandleFunc("/v1/sessions/with-thought", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("include_thoughts") != "1" {
			t.Error("session detail did not request saved thoughts")
		}
		_, _ = w.Write([]byte(`{"channel":"pico","messages":[
			{"role":"user","content":"查看进度"},
			{"role":"assistant","content":"**已完成**","reasoning_content":"先核对历史记录。"}
		]}`))
	})
	mux.HandleFunc("/v1/sessions/with-upload", func(w http.ResponseWriter, r *http.Request) {
		uploads, _ := json.Marshal([]map[string]string{
			{"filename": "周报.txt", "path": "/workspace/.artifacts/uploads/" + historyUploadID + "/周报.txt", "type": "file"},
			{"filename": "历史图片.png", "path": "/workspace/.artifacts/uploads/" + historyImageID + "/历史图片.png", "type": "image"},
		})
		_ = json.NewEncoder(w).Encode(protocol.SessionDetail{
			Messages: []protocol.Message{{Role: "user",
				Content: "\n\n<uploaded_files>\n" + string(uploads) + "\n</uploaded_files>"}},
		})
	})
	historyPNG := clipboardPNG(t)
	mux.HandleFunc("GET "+protocol.PicoUploadsRoute+"{id}/{name}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-device" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.PathValue("id") == historyUploadID && r.PathValue("name") == "周报.txt":
			_, _ = w.Write([]byte(historyReport))
		case r.PathValue("id") == historyImageID && r.PathValue("name") == "历史图片.png":
			_, _ = w.Write(historyPNG)
		default:
			http.NotFound(w, r)
		}
	})
	up := websocket.Upgrader{}
	mux.HandleFunc("/v1/events", func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		_ = ws.WriteJSON(protocol.EventFrame{Type: "hello", Epoch: "initial"})
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	})
	mux.HandleFunc("/pico/ws", func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			var frame protocol.PicoFrame
			if ws.ReadJSON(&frame) != nil {
				return
			}
			select {
			case f.sent <- frame:
			case <-r.Context().Done():
				return
			}
			select {
			case code := <-f.reject:
				_ = ws.WriteJSON(protocol.PicoFrame{Type: protocol.TypeError, Payload: map[string]any{"request_id": frame.ID, "code": code}})
				continue
			default:
			}
			_ = ws.WriteJSON(protocol.PicoFrame{Type: "message.ack", Payload: map[string]any{"client_msg_id": frame.ID}})
			_ = ws.WriteJSON(protocol.PicoFrame{Type: "message.create", ID: "m" + frame.ID, Payload: map[string]any{"content": "**已收"}})
			_ = ws.WriteJSON(protocol.PicoFrame{Type: "message.update", ID: "m" + frame.ID, Payload: map[string]any{"content": "**已收到**", "final": true}})
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	f.endpoint = server.URL
	return f
}

func (f *harness) start(t *testing.T, w, h int, local bool, registry *store.Registry) {
	t.Helper()
	f.startOn(t, w, h, local, !local, registry)
}

func (f *harness) startOn(t *testing.T, w, h int, local, phone bool, registry *store.Registry) {
	t.Helper()
	var host store.LocalConnector
	if local {
		host = testLocal(f.endpoint)
	}
	s := store.NewAppStore(t.Context(), registry, host)
	t.Cleanup(s.Close)
	s.Dispatch = func(fn func()) {
		select {
		case f.updates <- fn:
		case <-t.Context().Done():
		}
	}
	p := New(s, phone)
	s.Notify = p.Update
	f.pane = p
	t.Cleanup(p.Close)
	state := shell.New()
	slots := shell.WithChat(state, p)
	f.Tester = ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, w, h)
	f.SetLocale("zh-Hans")
	p.Start()
	if !local {
		f.wait(t, func() bool { return !p.connecting })
	}
}

// Match a window frame: process queued model updates before building the view.
func (f *harness) Frame() {
	for {
		select {
		case fn := <-f.updates:
			fn()
		default:
			f.Tester.Frame()
			return
		}
	}
}

func (f *harness) wait(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.After(6 * time.Second)
	for {
		f.Frame()
		if ready() {
			return
		}
		select {
		case fn := <-f.updates:
			fn()
		case <-deadline:
			t.Fatalf("timed out, texts=%q", f.Texts())
		}
	}
}

func (f *harness) click(t *testing.T, label string) {
	t.Helper()
	if err := f.Click(label); err != nil {
		t.Fatalf("click %q: %v, texts=%q", label, err, f.Texts())
	}
}

func (f *harness) ready(t *testing.T) {
	t.Helper()
	f.wait(t, func() bool {
		for _, src := range f.pane.catalog {
			if src.loading {
				return false
			}
		}
		s := f.pane.snapshot
		return s.ChatConnected && !s.ChatLoading && !f.pane.connecting
	})
	c := f.pane.catalog
	if len(c.lookup("file").Items) != 3 || len(c.lookup("skill").Items) != 2 || len(c.lookup("command").Items) != 2 {
		t.Fatalf("unexpected context sources: %+v", c)
	}
}

func (f *harness) checkFrame(t *testing.T, want string) {
	t.Helper()
	select {
	case frame := <-f.sent:
		if frame.Type != "message.send" || frame.Payload["content"] != want || frame.Payload["attachments"] != nil ||
			frame.Payload["stream"] != true {
			t.Fatalf("outbound frame=%+v want %q", frame, want)
		}
	case <-time.After(4 * time.Second):
		t.Fatalf("nothing sent, texts=%q", f.Texts())
	}
}

func (f *harness) snapshot(t *testing.T, name string) {
	t.Helper()
	dir := os.Getenv("PICOBOT_SNAPSHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, f.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestLaunchUsesMainChatUntilUserCreatesAnother(t *testing.T) {
	f := testGateway(t,
		protocol.SessionSummary{Key: "with-upload", Channel: "pico", ChatID: "unrelated", Title: "其他会话"},
		protocol.SessionSummary{Key: "not-pico", Channel: "slack", ChatID: "main"},
		protocol.SessionSummary{Key: "with-thought", Channel: "pico", ChatID: "pico:main"},
	)
	f.start(t, 1160, 760, true, nil)
	checkMain := func() {
		t.Helper()
		f.ready(t)
		s := f.pane.store.Snapshot()
		if s.ActiveSession.ChatID != "main" || s.ActiveSession.Key != "with-thought" || len(s.Messages) != 3 || !f.HasText("已完成") {
			t.Fatalf("main history not restored: session=%+v messages=%+v", s.ActiveSession, s.Messages)
		}
	}
	checkMain()
	f.wait(t, func() bool { return f.HasText("其他会话") })
	f.click(t, "其他会话")
	f.ready(t)
	if !f.HasText("周报.txt") || f.HasText("已完成") || f.pane.current.chat != "unrelated" {
		t.Fatalf("could not reopen an existing Pico chat: %q", f.Texts())
	}
	f.click(t, "主会话")
	checkMain()
	f.click(t, "消息")
	f.Type("留在主会话")
	f.click(t, "新建会话")
	f.ready(t)
	separate := f.pane.store.Snapshot()
	if id := separate.ActiveSession.ChatID; id == "" || id == "main" || separate.ActiveSession.Key != "" ||
		len(separate.Messages) != 0 || len(f.pane.input.Draft()) != 0 {
		t.Fatalf("manual chat was not independent: %+v", separate.ActiveSession)
	}
	f.pane.store.ReconnectAll()
	f.ready(t)
	if f.pane.store.Snapshot().ActiveSession.ChatID != separate.ActiveSession.ChatID {
		t.Fatal("reconnecting replaced the manually selected chat")
	}
	f.click(t, "消息")
	f.Type("新会话草稿")
	f.click(t, "主会话")
	checkMain()
	if got := f.pane.input.Draft().String(); got != "留在主会话" {
		t.Fatalf("main draft lost after returning: %q", got)
	}
	if f.HasText("新会话草稿") {
		t.Fatal("unsent draft appeared in recent chats")
	}
	f.click(t, "新建会话")
	f.ready(t)
	if f.pane.current.chat != separate.ActiveSession.ChatID || f.pane.input.Draft().String() != "新会话草稿" {
		t.Fatal("the unsent draft in a manually created chat was lost")
	}
	f.click(t, "新建会话")
	f.ready(t)
	if id := f.pane.store.Snapshot().ActiveSession.ChatID; id == "" || id == "main" || id != separate.ActiveSession.ChatID || f.pane.input.Draft().String() != "新会话草稿" {
		t.Fatalf("repeated new chat lost draft: %q", id)
	}
	f.pane.Close()
	f.pane.store.Close()
	f.start(t, 760, 530, true, nil)
	checkMain()
}

func TestMainHistoryRetryKeepsSelectionAndDraft(t *testing.T) {
	f := testGateway(t, protocol.SessionSummary{Key: "retry", Channel: "pico", ChatID: "main"})
	f.start(t, 1160, 760, true, nil)
	f.ready(t)
	if !f.HasText("无法加载历史消息。") || f.HasText("有什么可以帮你？") {
		t.Fatalf("failed history looks like an empty chat: %q", f.Texts())
	}
	f.click(t, "消息")
	f.Type("重试时保留")
	f.click(t, "重试")
	f.ready(t)
	if f.pane.current.chat != "main" || f.pane.input.Draft().String() != "重试时保留" || !f.HasText("恢复的历史消息") {
		t.Fatalf("retry lost the main chat, its history or draft: %q", f.Texts())
	}
}

// Use a paired Gateway without touching the system keychain.
type pairedSecrets struct{}

func (pairedSecrets) Get(string) ([]byte, error) { return []byte("test-device"), nil }
func (pairedSecrets) Set(string, []byte) error   { return nil }
func (pairedSecrets) Delete(string) error        { return nil }

func TestRemoteOnlyDesktopStillUsesDesktopInput(t *testing.T) {
	f := testGateway(t)
	registry := store.NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), pairedSecrets{})
	if err := registry.Save(store.SavedGateway{ID: "remote", Name: "Studio", Endpoint: f.endpoint}, "test-device"); err != nil {
		t.Fatal(err)
	}
	f.startOn(t, 760, 530, false, false, registry)
	f.ready(t)
	if f.HasText("配对设备") {
		t.Fatal("unexpected phone pairing prompt")
	}
	f.click(t, "消息")
	f.Type("远程桌面")
	f.Key(0, ui.KeyEnter)
	f.checkFrame(t, "远程桌面")
}

func TestMobileRestoresMainAndSwitchesInDrawer(t *testing.T) {
	f := testGateway(t, protocol.SessionSummary{Key: "with-thought", Channel: "pico", ChatID: "main"})
	registry := store.NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), pairedSecrets{})
	if err := registry.Save(store.SavedGateway{ID: "remote", Name: "Studio", Endpoint: f.endpoint}, "test-device"); err != nil {
		t.Fatal(err)
	}
	f.start(t, 375, 812, false, registry)
	f.UsePointer(ui.PointerTouch, 1)
	f.SetInsets(44, 0, 330, 0)
	f.ready(t)
	if !f.HasText("已完成") || !f.HasText("主会话") || f.pane.current.chat != "main" {
		t.Fatalf("paired launch did not restore main: %q", f.Texts())
	}
	f.click(t, "消息")
	f.Key(0, ui.KeyUp)
	if got := f.pane.input.Draft().String(); got != "查看进度" {
		t.Fatalf("recalled saved history = %q", got)
	}
	f.Key(0, ui.KeyDown)
	for _, action := range []string{"新建会话", "主会话"} {
		f.click(t, "打开侧边栏")
		f.Advance(time.Second)
		f.snapshot(t, "chat-drawer")
		f.click(t, action)
		f.Advance(time.Second)
		f.ready(t)
		if f.HasText("新建会话") || f.HasText("已完成") != (action == "主会话") || f.HasText("主会话") != (action == "主会话") {
			t.Fatalf("wrong view after %s: %q", action, f.Texts())
		}
		if action == "新建会话" {
			f.click(t, "消息")
			f.Key(0, ui.KeyUp)
			if len(f.pane.input.Draft()) != 0 {
				t.Fatal("new chat recalled another session's input")
			}
		}
	}
}

func TestDesktopContextToGateway(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.SetTitleBar(ui.TitleBar{Height: 40, Left: 66, Bottom: 26})
	f.Frame()
	f.ready(t)
	f.Advance(time.Second)
	f.snapshot(t, "chat-empty")
	if f.pane.store.Snapshot().ActiveGatewayID != "local" {
		t.Fatal("desktop did not default to this computer")
	}
	if got := f.pane.store.Snapshot().ActiveSession; got.ChatID != "main" || got.Channel != "pico" || got.Key != "" {
		t.Fatalf("first launch should open the empty main chat: %+v", got)
	}
	for _, label := range []string{"使用本机", "连接网关", "配对设备", "Studio", "@ 文件", "$ 技能", "/ 命令", "@", "$", "/"} {
		if _, ok := f.Find(label); ok {
			t.Errorf("unexpected chat control %q", label)
		}
	}
	if !f.Focused("消息") {
		t.Fatal("desktop cannot start typing immediately")
	}
	f.Type("$sum")
	f.Key(0, ui.KeyTab)
	f.Type(" $rev")
	f.Key(0, ui.KeyTab)
	f.Type(" 比较 @AG")
	f.Key(0, ui.KeyDown)
	f.snapshot(t, "chat-picker")
	f.Key(0, ui.KeyEnter)
	f.Type(" 和 @周")
	f.Key(0, ui.KeyEnter)
	if len(f.pane.store.Snapshot().Messages) != 0 {
		t.Fatal("selected a context and submitted in one step")
	}
	f.Key(0, ui.KeyEnter)
	f.checkFrame(t, "/use summarize,review 比较 [file:memory/AGENTS.md] 和 [file:memory/周报.md]")
	f.wait(t, func() bool {
		// The socket can finish before the corresponding window update runs.
		// Check the snapshot used for this frame and the independent send result.
		s := f.pane.snapshot
		return !f.pane.input.sending && len(s.Messages) == 2 && !s.Messages[0].Queued && s.Messages[1].Done
	})
	f.Advance(time.Second)
	if !f.HasText("已收到") || len(f.pane.input.Draft()) != 0 {
		t.Fatalf("chat failed to settle: %q, %q", f.Texts(), f.pane.input.Draft())
	}
	if b, ok := f.Find("新建会话"); !ok || b.X+b.W > theme.RailWidth+theme.LeftWidth {
		t.Fatal("new chat should stay in the sidebar after the first reply")
	}
	f.snapshot(t, "chat-sent")
	f.Key(0, ui.KeyUp)
	if d := f.pane.input.Draft(); len(d) < 4 || d[0].Ref == nil || d[0].Ref.ID != "summarize" {
		t.Fatalf("recalled input lost its references: %+v", d)
	}
	f.Key(0, ui.KeyDown)
	f.Type("/he")
	f.Key(0, ui.KeyEnter)
	f.click(t, "发送")
	f.checkFrame(t, "/help")
}

func (f *harness) receive(kind, id string, payload map[string]any) {
	f.pane.store.ApplyPicoFrame(protocol.PicoFrame{Type: kind, ID: id, Payload: payload})
	f.Frame()
	f.Advance(time.Second)
}

func TestRejectedResendKeepsInputAndDistinguishesUnknownDelivery(t *testing.T) {
	for _, size := range []struct {
		name          string
		width, height int
	}{{"desktop", 760, 530}, {"phone", 375, 812}} {
		t.Run(size.name, func(t *testing.T) {
			f := testGateway(t)
			phone := size.name == "phone"
			f.startOn(t, size.width, size.height, true, phone, nil)
			if phone {
				f.UsePointer(ui.PointerTouch, 1)
				f.SetInsets(44, 0, 330, 0)
			}
			f.ready(t)
			s := f.pane.store
			gw, current := s.ActiveSession()
			file := protocol.Attachment{Filename: "draft.txt", URL: "data:text/plain;base64,MQ=="}
			f.reject <- "delivery_failed"
			id, err := s.SendMessage("请保留附件", file)
			if err != nil {
				t.Fatal(err)
			}
			f.wait(t, func() bool { return f.HasText("重新发送") })
			f.reject <- "delivery_failed"
			f.click(t, "重新发送")
			f.wait(t, func() bool {
				rows := s.Snapshot().Messages
				return len(rows) == 1 && rows[0].ID != id && rows[0].Cancelled()
			})
			if err := s.NewChat(gw); err != nil {
				t.Fatal(err)
			}
			f.wait(t, func() bool { return s.Snapshot().ChatConnected && len(s.Snapshot().Messages) == 0 })
			if err := s.OpenSession(gw, current); err != nil {
				t.Fatal(err)
			}
			f.wait(t, func() bool { return s.Snapshot().ChatConnected && f.HasText("重新发送") })
			rows := s.Snapshot().Messages
			if len(rows) != 1 || rows[0].Text != "请保留附件" || len(rows[0].Media) != 1 || rows[0].Media[0].URL != file.URL {
				t.Fatalf("lost rejected draft: %+v", rows)
			}
			f.reject <- "receipt_unavailable"
			f.click(t, "重新发送")
			f.wait(t, func() bool { return f.HasText("发送结果待确认") })
			if f.HasText("重新发送") {
				t.Fatal("offered a fresh request for a delivery that may have already executed")
			}
		})
	}
}

func (f *harness) beginTurn(id string) {
	f.receive("typing.start", "", map[string]any{"turn_id": id})
}

func (f *harness) completeTurn(id string) {
	f.receive("typing.stop", "", map[string]any{"turn_id": id, "turn_status": "completed"})
}

func testToolCall(id, name, args string) map[string]any {
	return map[string]any{"id": id, "function": map[string]any{"name": name, "arguments": args}}
}

func TestThinkingInChat(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.ready(t)
	f.receive("message.create", "user", map[string]any{"role": "user", "content": "比较两个方案"})
	f.beginTurn("user")
	if !f.HasText("已工作 ") || f.HasText("思考过程") {
		t.Fatalf("missing waiting indicator: %q", f.Texts())
	}
	f.snapshot(t, "chat-thinking-wait")
	f.receive("message.create", "step", map[string]any{"kind": "thought", "content": "先比较**成本**。"})
	f.receive("message.update", "step", map[string]any{"kind": "thought", "content": "先比较**成本**。\n\n再比较交付时间。"})
	if d, ok := f.AccessByRole(ui.RoleDisclosure, "思考中…"); !ok || !d.Expanded ||
		!f.HasText("再比较交付时间。") || strings.Count(strings.Join(f.Texts(), ""), "思考中…") != 1 {
		t.Fatalf("expected one expanded, streaming thought: %q", f.Texts())
	}
	f.snapshot(t, "chat-thinking-live")
	f.receive("message.create", "answer", map[string]any{"content": "推荐方案一。"})
	if !f.HasText("推荐方案一。") || f.HasText("思考中…") || f.HasText("再比较交付时间。") {
		t.Fatalf("thought should fold when the reply starts: %q", f.Texts())
	}
	f.completeTurn("user")
	f.openWork(t)
	f.click(t, "思考过程")
	f.Advance(time.Second)
	if !f.HasText("再比较交付时间。") || !f.HasText("推荐方案一。") {
		t.Fatalf("could not read the full thought alongside the reply: %q", f.Texts())
	}
	f.snapshot(t, "chat-thinking-open")
	f.Key(0, ui.KeySpace)
	f.Advance(time.Second)
	if f.HasText("再比较交付时间。") {
		t.Fatal("Space did not collapse the thought")
	}
	f.beginTurn("second")
	f.receive("message.create", "plain", map[string]any{"content": "直接回复", "final": true})
	if f.HasText("思考中…") || !f.HasText("直接回复") {
		t.Fatalf("pending indicator outlived the first answer: %q", f.Texts())
	}
	f.completeTurn("second")
}

func TestLongThoughtOpensAtStart(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.ready(t)
	f.receive("message.create", "user", map[string]any{"role": "user", "content": "比较方案"})
	f.beginTurn("user")
	text := "第一段\n\n" + strings.Repeat("这是一段很长的记录。\n\n", 75) + "最后一段"
	f.receive("message.create", "long", map[string]any{"kind": "thought", "content": text})
	f.receive("message.create", "reply", map[string]any{"content": "结论", "final": true})
	f.completeTurn("user")
	f.openWork(t)
	before, _ := f.Find("思考过程")
	f.click(t, "思考过程")
	f.Advance(time.Second)
	after, found := f.Find("思考过程")
	first, visible := f.Find("第一段")
	if !found || !visible || first.H <= 0 || after.Y != before.Y {
		t.Fatalf("opening a long thought moved its heading: %+v -> %+v, first paragraph %+v", before, after, first)
	}
	f.Scroll(330, 210, 0, 100000)
	f.Advance(time.Second)
	last, found := f.Find("最后一段")
	input, _ := f.Find("消息")
	if !found || last.H <= 0 || last.Y+last.H > input.Y {
		t.Fatalf("cannot scroll to the end of the thought: %+v, composer %+v", last, input)
	}
}

func TestThoughtDisclosureKeepsUserChoice(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.ready(t)
	f.SetLocale("en")
	f.beginTurn("compare")
	f.receive("message.create", "one", map[string]any{"kind": "thought", "content": "Compare costs."})
	f.click(t, "Thinking…")
	f.receive("message.update", "one", map[string]any{"content": "Compare costs and timing."})
	if f.HasText("Compare costs") {
		t.Fatal("a streaming update reopened the folded thought")
	}
	f.click(t, "Thinking…")
	f.receive("message.create", "tool", map[string]any{"kind": "tool_calls", "tool_calls": []any{testToolCall("one", "compare", "")}})
	if !f.HasText("Compare costs and timing.") || f.HasText("Thinking…") {
		t.Fatalf("tool activity lost the user's choice: %q", f.Texts())
	}
	f.receive("message.create", "two", map[string]any{"kind": "thought", "content": "Check dates."})
	f.receive("typing.stop", "", map[string]any{"turn_id": "compare", "turn_status": "stopped"})
	if !f.HasText("Thinking stopped") || f.HasText("Check dates.") || !f.HasText("Compare costs and timing.") {
		t.Fatalf("interrupted thought changed another disclosure: %q", f.Texts())
	}
	if err := f.pane.store.NewChat("local"); err != nil {
		t.Fatal(err)
	}
	f.ready(t)
	f.receive("message.create", "one", map[string]any{"kind": "thought", "content": "Another chat.", "final": true})
	if !f.HasText("Reasoning") || f.HasText("Another chat.") {
		t.Fatalf("expanded state leaked between chats: %q", f.Texts())
	}
}

func TestMobileThoughtHistory(t *testing.T) {
	f := newHarness(t, 375, 812, false)
	f.SetDark(true)
	f.UsePointer(ui.PointerTouch, 1)
	f.SetInsets(44, 0, 330, 0)
	f.click(t, "配对设备")
	f.Type(f.endpoint)
	f.click(t, "配对码")
	f.Type("123456")
	f.Key(0, ui.KeyEnter)
	f.ready(t)
	if err := f.pane.store.OpenSession(f.pane.current.gateway, protocol.SessionSummary{
		Key: "with-thought", ChatID: "history", Channel: "pico",
	}); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool { return f.HasText("已完成") })
	f.openWork(t)
	d, ok := f.AccessByRole(ui.RoleDisclosure, "思考过程")
	if !ok || d.Expanded || f.HasText("先核对历史记录。") || f.HasText("思考中…") {
		t.Fatalf("expected a collapsed historical thought: %q", f.Texts())
	}
	b := d.Bounds
	f.FingerDown(b.X+b.W/2, b.Y+b.H/2)
	f.FingerUp(b.X+b.W/2, b.Y+b.H/2)
	f.Advance(time.Second)
	text, found := f.Find("先核对历史记录。")
	input, _ := f.Find("消息")
	if !found || text.Y < 44 || text.Y+text.H > input.Y || input.Y+input.H > 812-330 {
		t.Fatalf("expanded thought overlaps the composer or keyboard: %+v, %+v, %q", text, input, f.Texts())
	}
	f.snapshot(t, "chat-thinking-mobile")
}

func TestMobilePairAndPick(t *testing.T) {
	f := newHarness(t, 375, 812, false)
	f.SetDark(true)
	f.SetInsets(44, 0, 34, 0)
	f.UsePointer(ui.PointerTouch, 1)
	f.Frame()
	if f.HasText("使用本机") {
		t.Fatal("mobile has a local connection option")
	}
	f.click(t, "配对设备")
	f.Type(f.endpoint)
	f.click(t, "配对码")
	f.Type("123456")
	f.snapshot(t, "chat-pair")
	f.Key(0, ui.KeyEnter)
	f.ready(t)
	if got := f.pane.store.Snapshot().ActiveSession; got.ChatID != "main" || got.Channel != "pico" {
		t.Fatalf("pairing did not open the main chat: %+v", got)
	}
	f.SetInsets(44, 0, 330, 0)
	f.Frame()
	f.click(t, "消息")
	f.Type("查看@")
	for _, name := range []string{"发送", "消息", "周报.md", "添加附件"} {
		b, ok := f.Find(name)
		if !ok || b.H <= 0 || b.Y < 44 || b.Y+b.H > 812-330 {
			t.Fatalf("%q outside the usable screen with the keyboard up: %+v", name, b)
		}
	}
	if f.HasText("探索") {
		t.Fatal("mobile dock overlaps the chat while the keyboard is up")
	}
	f.snapshot(t, "chat-touch")
	f.click(t, "周报.md")
	f.click(t, "发送")
	f.checkFrame(t, "查看[file:memory/周报.md]")
	f.wait(t, func() bool { return len(f.pane.snapshot.Messages) == 2 })
	if _, ok := f.Find("新建会话"); ok {
		t.Fatal("mobile showed a new-chat button outside the drawer")
	}
	f.click(t, "消息")
	f.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, clipboardPNG(t)))))
	f.Command("paste")
	f.wait(t, func() bool { return len(f.pane.input.attachments) == 1 })
	for _, name := range []string{"移除 粘贴的图片.png", "消息", "发送"} {
		b, ok := f.Find(name)
		if !ok || b.H <= 0 || b.Y < 44 || b.Y+b.H > 812-330 {
			t.Fatalf("%q outside the usable screen after pasting with the keyboard up: %+v", name, b)
		}
	}
	f.snapshot(t, "chat-touch-pasted")
	f.click(t, "粘贴的图片.png")
	f.wait(t, func() bool { return f.HasText("关闭预览") && !f.HasText("正在打开预览") })
	dialog, found := f.Access("附件预览")
	if !found || dialog.Bounds.Y < 44 || dialog.Bounds.Y+dialog.Bounds.H > 812-330 || f.HasText("无法预览") {
		t.Fatalf("mobile preview outside the usable area: %+v, labels %q", dialog.Bounds, f.Texts())
	}
	f.snapshot(t, "attachment-mobile-preview")
	f.click(t, "关闭预览")
	f.click(t, "移除 粘贴的图片.png")
	f.SetInsets(44, 0, 34, 0)
	if !f.HasText("探索") {
		t.Fatal("mobile dock did not return when the keyboard closed")
	}
}

func TestDesktopGuttersAndAttachmentOnlyMessage(t *testing.T) {
	const width = 1660
	f := newHarness(t, width, 780, true)
	f.ready(t)
	f.click(t, "收起右侧栏")

	title := make(chan string, 1)
	selection := make(chan struct{})
	dir := t.TempDir()
	report, extra := filepath.Join(dir, "周报.txt"), filepath.Join(dir, "extra.txt")
	for _, path := range []string{report, extra} {
		if err := os.WriteFile(path, []byte("hello"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	f.pane.PickFiles = func(label string) ([]string, error) {
		title <- label
		select {
		case <-selection:
			return []string{report, extra}, nil
		case <-t.Context().Done():
			return nil, nil
		}
	}
	f.Frame()
	left, leftOK := f.Find("添加附件")
	right, rightOK := f.Find("发送")
	leftGutter := left.X - theme.RailWidth - theme.LeftWidth
	rightGutter := width - right.X - right.W
	if !leftOK || !rightOK || min(leftGutter, rightGutter) < 130 || max(leftGutter-rightGutter, rightGutter-leftGutter) > 12 {
		t.Fatalf("composer is not centered with wide gutters: left %.1f, right %.1f", leftGutter, rightGutter)
	}
	f.click(t, "添加附件")
	select {
	case got := <-title:
		if got != "添加附件" {
			t.Fatalf("picker title = %q", got)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("file picker did not open")
	}
	f.Frame()
	if f.HasText("正在添加附件") || len(f.pane.input.attachments) != 0 {
		t.Fatalf("opening the picker displayed attachment content: %q", f.Texts())
	}
	close(selection)
	f.wait(t, func() bool { return len(f.pane.input.attachments) == 2 })
	f.click(t, "移除 extra.txt")
	f.click(t, "发送")
	select {
	case frame := <-f.sent:
		wire, _ := json.Marshal(frame.Payload["attachments"])
		var files []protocol.Attachment
		if err := json.Unmarshal(wire, &files); err != nil {
			t.Fatal(err)
		}
		want := protocol.Attachment{Type: "file", Filename: "周报.txt", URL: "data:text/plain;base64,aGVsbG8="}
		if frame.Type != "message.send" || frame.Payload["content"] != "" || len(files) != 1 || files[0] != want {
			t.Fatalf("attachment-only frame = %+v", frame)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("attachment-only message did not reach the Gateway")
	}
	f.wait(t, func() bool {
		return len(f.pane.input.attachments) == 0 && f.HasText("周报.txt") && f.HasText("已收到")
	})
	if err := f.pane.store.OpenSession("local", protocol.SessionSummary{Key: "with-upload", ChatID: "history", Channel: "pico"}); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool {
		snapshot := f.pane.store.Snapshot()
		return !snapshot.ChatLoading && snapshot.ActiveSession.Key == "with-upload" && f.HasText("周报.txt")
	})
	messages := f.pane.store.Snapshot().Messages
	if len(messages) != 1 || messages[0].Text != "" || len(messages[0].Media) != 2 || messages[0].Media[0].Filename != "周报.txt" {
		t.Fatalf("attachment-only history entry = %+v", messages)
	}
	f.click(t, "周报.txt")
	f.wait(t, func() bool { return f.HasText("复制全文") })
	f.click(t, "复制全文")
	if got := f.Clipboard(); got != historyReport {
		t.Fatalf("history attachment copied %q, want %q", got, historyReport)
	}
	f.Key(0, ui.KeyEscape)
	f.click(t, "历史图片.png")
	f.wait(t, func() bool { return f.HasText("关闭预览") && !f.HasText("正在打开预览") })
	if f.HasText("无法预览") {
		t.Fatalf("history image preview failed: %q", f.Texts())
	}
}

func TestPasteAttachmentsIntoComposer(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.SetDark(true)
	f.pane.PickFiles = func(string) ([]string, error) { return nil, nil }
	f.ready(t)
	f.click(t, "收起右侧栏")
	f.click(t, "消息")
	f.SetClipboard("请看看")
	f.Key(ui.Cmd, ui.KeyV)

	report := filepath.Join(t.TempDir(), "周报.txt")
	if err := os.WriteFile(report, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	files, err := transfer.FileData(report)
	if err != nil {
		t.Fatal(err)
	}
	f.SetClipboardData(files)
	f.Key(ui.Cmd, ui.KeyV)

	pngData := clipboardPNG(t)
	f.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngData))))
	f.Command("paste")
	longText := "  开头\n" + strings.Repeat("要保留的完整段落。\n", maxInlinePasteRunes/8+1) + "结尾  "
	f.SetClipboard(longText)
	f.Key(ui.Cmd, ui.KeyV)
	f.wait(t, func() bool {
		return len(f.pane.input.attachments) == 3 && len(f.pane.input.attachmentLoads) == 0
	})
	input := f.pane.input
	if input.Draft().String() != "请看看" || input.attachments[0].Filename != "周报.txt" ||
		input.attachments[1].Filename != "粘贴的图片.png" || input.attachments[2].Filename != "pasted-text.txt" {
		t.Fatalf("pasted draft = %q, attached = %+v", input.Draft().String(), input.attachments)
	}
	editor, editorOK := f.Find("消息")
	imageCard, imageOK := f.Find("粘贴的图片.png")
	imageRemove, removeOK := f.Find("移除 粘贴的图片.png")
	textCard, textOK := f.Find("移除 长文本")
	attach, attachOK := f.Find("添加附件")
	send, sendOK := f.Find("发送")
	if !editorOK || !imageOK || !removeOK || !textOK || !attachOK || !sendOK ||
		max(imageRemove.Y+imageRemove.H, textCard.Y+textCard.H) > editor.Y ||
		editor.Y+editor.H > attach.Y || attach.Y != send.Y || attach.H != send.H {
		t.Fatalf("preview, editor and actions overlap or are misaligned: %+v %+v %+v %+v", imageRemove, editor, attach, send)
	}
	pixel := f.Image().RGBAAt(int(imageCard.X+imageCard.W/2), int(imageCard.Y+imageCard.H/2))
	if pixel.B < 130 || pixel.G < 90 {
		t.Fatalf("pasted image thumbnail did not render: %+v", pixel)
	}
	f.snapshot(t, "chat-pasted-draft")

	f.click(t, "粘贴的图片.png")
	f.wait(t, func() bool { return f.HasText("关闭预览") && !f.HasText("正在打开预览") })
	largePixel := f.Image().RGBAAt(580, 380)
	if largePixel.B < 130 || largePixel.G < 90 {
		t.Fatalf("large image did not render in the preview: %+v", largePixel)
	}
	f.snapshot(t, "attachment-image-preview")
	f.Key(0, ui.KeyEscape)
	f.click(t, "长文本")
	f.wait(t, func() bool { return f.HasText("复制全文") && f.HasText("开头") })
	f.Scroll(580, 380, 0, 100_000)
	if !f.HasText("结尾") {
		t.Fatal("could not scroll to the end of the long text preview")
	}
	f.click(t, "复制全文")
	if f.Clipboard() != longText {
		t.Fatal("copying the long text preview changed its content")
	}
	f.snapshot(t, "attachment-text-preview")
	f.click(t, "关闭预览")

	f.click(t, "移除 周报.txt")
	f.click(t, "发送")
	select {
	case frame := <-f.sent:
		wire, _ := json.Marshal(frame.Payload["attachments"])
		var attached []protocol.Attachment
		if err := json.Unmarshal(wire, &attached); err != nil {
			t.Fatal(err)
		}
		wantImage := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngData)
		wantText := "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte(longText))
		if frame.Type != "message.send" || frame.Payload["content"] != "请看看" || len(attached) != 2 ||
			attached[0].Type != "image" || attached[0].URL != wantImage ||
			attached[1].Type != "file" || attached[1].URL != wantText {
			t.Fatalf("pasted attachment frame content=%q, attachment count=%d", frame.Payload["content"], len(attached))
		}
	case <-time.After(4 * time.Second):
		t.Fatal("pasted attachment did not reach the Gateway")
	}
	f.wait(t, func() bool {
		return len(f.pane.input.attachments) == 0 && f.HasText("粘贴的图片.png") && f.HasText("长文本")
	})
	f.snapshot(t, "chat-pasted-sent")
	f.SetClipboard("")
	f.click(t, "长文本")
	f.wait(t, func() bool { return f.HasText("复制全文") })
	f.click(t, "复制全文")
	if f.Clipboard() != longText {
		t.Fatal("sent long text preview did not retain the original attachment")
	}
}

func clipboardPNG(t *testing.T) []byte {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, 24, 16))
	for y := range picture.Bounds().Dy() {
		for x := range picture.Bounds().Dx() {
			picture.SetRGBA(x, y, color.RGBA{R: uint8(10 + x*9), G: uint8(70 + y*10), B: 165, A: 255})
		}
	}
	var data bytes.Buffer
	if err := png.Encode(&data, picture); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestMinimumWindowAndDraftIsolation(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.click(t, "消息")
	f.Type("未发送的草稿")
	f.ready(t)
	if d := f.pane.input.Draft().String(); d != "未发送的草稿" {
		t.Fatalf("draft lost on connect: %q", d)
	}
	f.click(t, "消息")
	f.Type(" $sum")
	f.Key(0, ui.KeyEnter)
	f.Type(" $rev")
	f.Key(0, ui.KeyEnter)
	f.Type(" $sum")
	f.Key(0, ui.KeyEnter)
	f.snapshot(t, "chat-minimum")
	f.click(t, "探索")
	f.click(t, "对话")
	if len(f.pane.input.Draft()) < 3 {
		t.Fatal("draft lost after switching tabs")
	}
	f.click(t, "发送")
	f.checkFrame(t, "/use summarize,review 未发送的草稿 $summarize $review $summarize")
	f.wait(t, func() bool { return len(f.pane.snapshot.Messages) == 2 })
	f.click(t, "消息")
	f.Type("切换前的输入")
	if err := f.pane.store.NewChat("local"); err != nil {
		t.Fatal(err)
	}
	f.Frame()
	if len(f.pane.input.Draft()) != 0 {
		t.Fatal("draft leaked to a different session")
	}
}

func TestPromptValidatesExplicitSelections(t *testing.T) {
	cat := newCatalog()
	cat.lookup("skill").Items = []composer.Item{{ID: "review", Label: "Review"}, {ID: "summarize", Label: "Summarize"}}
	cat.lookup("command").Items = []composer.Item{{ID: "help", Label: "help"}, {ID: "use", Label: "use"}}
	input := cat.editor("one")
	l := locales.In("en")
	skill := composer.Part{Ref: &composer.Reference{Scope: "one", Kind: "skill", ID: "review", Label: "/wrong"}}
	summary := composer.Part{Ref: &composer.Reference{Scope: "one", Kind: "skill", ID: "summarize"}}
	cmd := composer.Part{Ref: &composer.Reference{Scope: "one", Kind: "command", ID: "help"}}
	use := composer.Part{Ref: &composer.Reference{Scope: "one", Kind: "command", ID: "use"}}
	for _, tc := range []struct {
		draft   composer.Draft
		want    string
		invalid bool
	}{
		{composer.Draft{{Text: "$review @test #123"}}, "$review @test #123", false},
		{composer.Draft{skill}, "/use review", false},
		{composer.Draft{skill, summary, skill}, "/use review,summarize", false},
		{composer.Draft{{Text: "/use "}, skill, {Text: " test"}}, "/use review test", false},
		{composer.Draft{{Text: "先用 "}, skill, {Text: " 审查，再用 "}, summary, {Text: " 总结"}}, "/use review,summarize 先用 $review 审查，再用 $summarize 总结", false},
		{composer.Draft{use, skill, {Text: "look here"}}, "/use review look here", false},
		{composer.Draft{cmd, {Text: "topic"}}, "/help topic", false},
		{composer.Draft{cmd, skill}, "", true},
		{composer.Draft{{Text: "x"}, cmd}, "", true},
		{composer.Draft{{Ref: &composer.Reference{Scope: "two", Kind: "skill", ID: "review"}}}, "", true},
		{composer.Draft{{Ref: &composer.Reference{Scope: "one", Kind: "skill", ID: "gone"}}}, "", true},
	} {
		got, err := cat.prompt(input, tc.draft, "", l)
		if got != tc.want || (err != nil) != tc.invalid {
			t.Errorf("prompt(%q)=%q,%v", tc.draft, got, err)
		}
	}
	if got, err := cat.prompt(input, composer.Draft{skill, {Text: " explain"}}, "excerpt", l); err != nil || got != "/use review > excerpt\n\nexplain" {
		t.Fatalf("quoted skill: %q %v", got, err)
	}
	for _, s := range []string{"45", "some$", "x^2", "(x)"} {
		if skillQuery(s) {
			t.Errorf("skill matched %q", s)
		}
	}
	if !skillQuery("plugin:review") {
		t.Fatal("plugin skill query rejected")
	}
}

func TestRegisterInlineSource(t *testing.T) {
	cat := newCatalog()
	cat = append(cat, &source{
		trigger:  '#',
		Provider: composer.Provider{Kind: "issue", Title: "Issue", Items: []composer.Item{{ID: "project/42", Label: "42"}}},
		inline:   func(id string) string { return "[issue:" + id + "]" },
	})
	input := cat.editor("one")
	tt := ui.NewTester(func(c *ui.Context) { input.View(c, composer.Options{AutoFocus: true, Label: "Message"}) }, 440, 240)
	tt.Type("Check #4")
	tt.Key(0, ui.KeyTab)
	got, err := cat.prompt(input, input.Draft(), "", locales.In("en"))
	if err != nil || got != "Check [issue:project/42]" {
		t.Fatalf("registered source: %q %v", got, err)
	}
}

func TestA2UICardInChatTimeline(t *testing.T) {
	t.Run("desktop", func(t *testing.T) {
		exerciseCardTimeline(t, newHarness(t, 760, 600, true))
	})
	t.Run("mobile with keyboard", func(t *testing.T) {
		f := testGateway(t)
		registry := store.NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), pairedSecrets{})
		if err := registry.Save(store.SavedGateway{ID: "remote", Name: "Studio", Endpoint: f.endpoint}, "test-device"); err != nil {
			t.Fatal(err)
		}
		f.start(t, 390, 780, false, registry)
		f.UsePointer(ui.PointerTouch, 1)
		f.SetInsets(44, 0, 330, 0)
		exerciseCardTimeline(t, f)
	})
}

func exerciseCardTimeline(t *testing.T, f *harness) {
	t.Helper()
	f.ready(t)

	// 1. Gateway streams an A2UI 1.0 interactive card into the chat timeline.
	f.receive("message.create", "ui-1", map[string]any{
		"kind":                 "a2ui",
		protocol.PicoA2UIEpoch: "live", protocol.PicoA2UISequence: 1,
		"content": "[Interactive UI: deploy-card]",
		"a2ui": []map[string]any{
			{
				"version": "1.0",
				"createSurface": map[string]any{
					"surfaceId":  "deploy-card",
					"instanceId": "deploy-1",
					"catalogId":  "https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json",
				},
			},
			{
				"version": "1.0",
				"updateComponents": map[string]any{
					"surfaceId": "deploy-card",
					"components": []map[string]any{
						{"id": "root", "component": "Card", "child": "body"},
						{"id": "body", "component": "Column", "children": []string{"title", "env_input", "deploy_btn"}},
						{"id": "title", "component": "Text", "text": map[string]any{"@path": "/heading"}, "variant": "h3"},
						{"id": "env_input", "component": "TextField", "label": "Target Environment", "value": map[string]any{"@path": "/env"}},
						{
							"id": "deploy_btn", "component": "Button", "child": "deploy_lbl", "variant": "primary",
							"action": map[string]any{
								"event": map[string]any{
									"name":    "confirm_deploy",
									"context": map[string]any{"env": map[string]any{"@path": "/env"}},
								},
							},
						},
						{"id": "deploy_lbl", "component": "Text", "text": "Deploy Now"},
					},
				},
			},
			{
				"version": "1.0",
				"updateDataModel": map[string]any{
					"surfaceId": "deploy-card",
					"path":      "/",
					"value":     map[string]any{"heading": "Release Approval", "env": ""},
				},
			},
		},
	})

	if !f.HasText("Release Approval") || !f.HasText("Target Environment") || !f.HasText("Deploy Now") {
		t.Fatalf("expected inline A2UI card in timeline, texts=%q", f.Texts())
	}

	// 2. Fill the TextField and click Deploy Now -> sends a2ui.action over /pico/ws.
	f.click(t, "Target Environment")
	f.Type("staging")
	f.Frame()
	f.Frame()
	f.click(t, "Deploy Now")
	f.Frame()

	select {
	case sent := <-f.sent:
		if sent.Type != "a2ui.action" {
			t.Fatalf("sent frame type = %q, want a2ui.action", sent.Type)
		}
		raw, _ := json.Marshal(sent.Payload["a2ui"])
		if !strings.Contains(string(raw), `"name":"confirm_deploy"`) || !strings.Contains(string(raw), `"env":"staging"`) {
			t.Fatalf("unexpected a2ui action payload: %s", string(raw))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a2ui.action WebSocket frame")
	}

	// 3. In-place updateDataModel updates the existing card without duplicating it.
	f.receive("message.create", "ui-2", map[string]any{
		"kind":                 "a2ui",
		protocol.PicoA2UIEpoch: "live", protocol.PicoA2UISequence: 2,
		"a2ui": []map[string]any{
			{
				"version": "1.0",
				"updateDataModel": map[string]any{
					"surfaceId": "deploy-card",
					"path":      "/heading",
					"value":     "Deployed to staging",
				},
			},
		},
	})
	if !f.HasText("Deployed to staging") || f.HasText("Release Approval") {
		t.Fatalf("expected in-place surface update, texts=%q", f.Texts())
	}

	f.receive("error", "expired", map[string]any{"code": "stale_action", "request_id": "old-action"})
	if !f.HasText("这张卡片已失效。") || !f.HasText("Deployed to staging") {
		t.Fatalf("missing expiry feedback or current card: %q", f.Texts())
	}

	// 4. deleteSurface removes the inline card cleanly.
	f.receive("message.create", "ui-3", map[string]any{
		"kind":                 "a2ui",
		protocol.PicoA2UIEpoch: "live", protocol.PicoA2UISequence: 3,
		"a2ui": []map[string]any{
			{
				"version":       "1.0",
				"deleteSurface": map[string]any{"surfaceId": "deploy-card"},
			},
		},
	})
	if f.HasText("Deployed to staging") {
		t.Fatalf("expected deleted surface to be removed, texts=%q", f.Texts())
	}
}

func TestCardInstanceIdentityAndStateLifetime(t *testing.T) {
	for _, sameBatch := range []bool{false, true} {
		name := "separate frames"
		if sameBatch {
			name = "one batch"
		}
		t.Run(name, func(t *testing.T) {
			f := newHarness(t, 760, 600, true)
			f.ready(t)
			type object = map[string]any
			message := func(kind string, props object) object {
				props["surfaceId"] = "survey"
				return object{"version": "1.0", kind: props}
			}
			card := func(title string) []object {
				return []object{
					message("createSurface", object{"instanceId": title, "catalogId": "https://picoclaw.dev/a2ui/v1_0/catalog.json"}),
					message("updateComponents", object{"components": []object{{"id": "root", "component": "Text", "text": title}}}),
				}
			}
			seq := 0
			show := func(id string, batch []object) {
				seq++
				f.receive("message.create", id, object{"kind": "a2ui", "a2ui": batch, protocol.PicoA2UIEpoch: "live", protocol.PicoA2UISequence: seq})
			}
			show("first", card("First card"))
			if !f.HasText("First card") {
				t.Fatal("first card missing")
			}
			removed := message("deleteSurface", object{})
			if sameBatch {
				show("second", append([]object{removed}, card("New card")...))
			} else {
				show("remove", []object{removed})
				if len(f.pane.ui.surfaces) != 0 || f.HasText("First card") {
					t.Fatal("deleted state was retained")
				}
				show("second", card("New card"))
			}
			if !f.HasText("New card") || f.HasText("First card") || len(f.pane.ui.surfaces) != 1 {
				t.Fatalf("stale UI after replacement: %q", f.Texts())
			}
			show("update", card("Updated card")[1:])
			if !f.HasText("Updated card") || len(f.pane.store.Snapshot().Messages) != 1 {
				t.Fatal("in-place update lost identity")
			}
		})
	}
}

func TestCardDraftRestoredOnlyForSameSessionAndInstance(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.ready(t)
	type obj = map[string]any
	show := func(instance, serverValue string) {
		f.receive("message.create", "ui-"+instance, obj{"kind": "a2ui", protocol.PicoA2UIEpoch: "live", protocol.PicoA2UISequence: 1, "a2ui": []obj{
			{"version": "1.0", "createSurface": obj{"surfaceId": "survey", "instanceId": instance, "catalogId": "https://picoclaw.dev/a2ui/v1_0/catalog.json",
				"components": []obj{{"id": "root", "component": "TextField", "label": "Nickname", "value": obj{"@path": "/name"}}},
				"dataModel":  obj{"name": serverValue}}},
		}})
	}
	check := func(want string) {
		t.Helper()
		info, ok := f.AccessByRole(ui.RoleTextField, "Nickname")
		if !ok || info.Value != want {
			t.Fatalf("field=%q want %q, texts=%q", info.Value, want, f.Texts())
		}
	}
	show("one", "")
	f.click(t, "Nickname")
	f.Type("Ada")
	f.Frame()
	check("Ada")
	old := f.pane.store.Snapshot()
	switchAway := func() {
		t.Helper()
		if err := f.pane.store.NewChat("local"); err != nil {
			t.Fatal(err)
		}
		f.ready(t)
		show("one", "")
		check("")
		if err := f.pane.store.OpenSession(old.ActiveGatewayID, old.ActiveSession); err != nil {
			t.Fatal(err)
		}
		f.ready(t)
	}
	switchAway()
	show("one", "")
	check("Ada")
	switchAway()
	show("one", "Server value")
	check("Server value")
	f.click(t, "Nickname")
	f.Type("New")
	f.Frame()
	switchAway()
	show("two", "")
	check("")
}

func TestCardSubmitStaysBusyUntilTurnCompletes(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.ready(t)
	type obj = map[string]any
	f.receive("message.create", "ui", obj{"kind": "a2ui", protocol.PicoA2UIEpoch: "live", protocol.PicoA2UISequence: 1, "a2ui": []obj{
		{"version": "1.0", "createSurface": obj{"surfaceId": "survey", "instanceId": "one", "catalogId": "https://picoclaw.dev/a2ui/v1_0/catalog.json", "components": []obj{
			{"id": "root", "component": "Button", "text": "Confirm", "action": obj{"event": obj{"name": "submit_layout"}}},
		}}},
	}})
	f.beginTurn("previous-turn")
	f.click(t, "Confirm")
	f.Frame()
	button, ok := f.AccessByRole(ui.RoleButton, "Confirm")
	if !ok || !button.Disabled || !button.Busy {
		t.Fatalf("submission not disabled: %+v", button)
	}
	f.completeTurn("previous-turn")
	if button, ok = f.AccessByRole(ui.RoleButton, "Confirm"); !ok || !button.Busy {
		t.Fatal("earlier typing.stop released a queued action")
	}
	select {
	case req := <-f.sent:
		f.receive(protocol.TypeA2UIActionDone, "done", obj{protocol.PayloadKeyRequestID: req.ID})
	case <-time.After(2 * time.Second):
		t.Fatal("missing card action")
	}
	if button, ok = f.AccessByRole(ui.RoleButton, "Confirm"); !ok || button.Disabled || button.Busy {
		t.Fatal("did not release card")
	}
}

func TestRetiredConversationReleasesItsDraft(t *testing.T) {
	main := protocol.SessionSummary{Key: "with-thought", Channel: "pico", ChatID: "main"}
	f := testGateway(t, main)
	f.start(t, 760, 530, true, nil)
	f.ready(t)
	f.click(t, "消息")
	f.Type("only in this conversation")
	key := f.pane.current
	if err := f.pane.store.NewChat("local"); err != nil {
		t.Fatal(err)
	}
	f.ready(t)
	if f.pane.drafts[key] == nil {
		t.Fatal("missing inactive conversation draft")
	}
	f.pane.Update(store.Change{Retired: []store.RetiredConversation{
		{Gateway: "local", SessionKey: "an-older-session", ChatID: "main"},
	}})
	if f.pane.drafts[key] == nil {
		t.Fatal("deleting a different session at the same address discarded the draft")
	}
	f.click(t, "消息")
	f.Type("keep until disconnected")
	f.Frame()
	f.pane.store.ApplyControlEvent("local", protocol.ControlEvent{Kind: "control.session.deleted", Payload: json.RawMessage(`{"key":"with-thought"}`)})
	f.Frame()
	if f.pane.drafts[key] != nil || f.pane.input.Draft().String() != "keep until disconnected" {
		t.Fatal("deleting an inactive session removed the wrong draft")
	}
	if result := <-f.pane.store.DisconnectGateway("local"); result.Err != nil {
		t.Fatal(result.Err)
	}
	f.Frame()
	if len(f.pane.drafts) != 0 || len(f.pane.input.Draft()) != 0 || len(f.pane.ui.surfaces) != 0 {
		t.Fatal("disconnected gateway retained conversation state")
	}
}

func TestCommandApproval(t *testing.T) {
	for _, tc := range []struct {
		width, height  int
		button, status string
		allow          bool
	}{
		{760, 530, "允许一次", "approved", true},
		{375, 812, "拒绝", "denied", false},
	} {
		t.Run(tc.button, func(t *testing.T) {
			f := newHarness(t, tc.width, tc.height, true)
			f.ready(t)
			var calls atomic.Int32
			f.mux.HandleFunc("POST /v1/approvals/review123/resolve", func(w http.ResponseWriter, r *http.Request) {
				var decision map[string]bool
				if json.NewDecoder(r.Body).Decode(&decision) != nil || len(decision) != 1 || decision["approve"] != tc.allow {
					t.Error("incorrect approval decision")
				}
				if calls.Add(1) == 1 {
					http.Error(w, "retry", 500)
					return
				}
				w.WriteHeader(204)
			})
			if tc.width == 375 {
				f.pane.phone = true
				f.UsePointer(ui.PointerTouch, 1)
				f.SetInsets(44, 0, 330, 0)
			}
			f.receive("message.create", "tool", map[string]any{"kind": "tool_calls", "tool_calls": []any{testToolCall("exec1", "exec", "")}})
			command := "echo " + strings.Repeat("sample ", 100)
			f.receive("message.create", "request", map[string]any{
				"kind": "approval", "content": "Approval required for an unknown exec command.",
				"approval": map[string]any{
					"token": "review123", "command": command, "reason": "check command",
					"expires_at": time.Now().Add(time.Minute).UnixMilli(),
				},
			})
			settle := func() { f.Advance(2 * time.Second) }
			settle()
			if !f.HasText("check command") {
				t.Fatalf("missing reason: %q", f.Texts())
			}
			if _, ok := f.Find(command); !ok {
				t.Fatal("missing command")
			}
			f.snapshot(t, "approval-"+tc.button)
			btn := f.bounds(t, ui.RoleButton, tc.button)
			if tc.width == 375 && btn.Y+btn.H > 482 {
				t.Fatalf("button behind keyboard: %+v", btn)
			}
			f.Scroll(float32(tc.width)/2, btn.Y-60, 0, 600)
			f.Frame()
			f.snapshot(t, "approval-scrolled-"+tc.button)
			f.click(t, "复制命令")
			if f.Clipboard() != command {
				t.Fatal("copy dropped command text")
			}
			if tc.allow {
				editor := f.bounds(t, ui.RoleTextField, "消息")
				if btn.Y+btn.H > editor.Y || editor.Y-btn.Y-btn.H > 40 {
					t.Fatalf("panel not above editor: %+v %+v", btn, editor)
				}
				f.click(t, "查看审批请求")
				f.Frame()
				if f.pane.reviewToken != "review123" {
					t.Fatal("missing preview")
				}
				f.Key(0, ui.KeyEscape)
				f.Frame()
			} else {
				if _, ok := f.AccessByRole(ui.RoleDialog, "待审批（1）"); !ok {
					t.Fatal("missing bottom sheet")
				}
			}
			f.click(t, "收起")
			f.Frame()
			settle()
			f.Frame()
			f.snapshot(t, "collapsed-"+tc.button)
			pill := f.bounds(t, ui.RoleButton, "待审批（1）")
			editor := f.bounds(t, ui.RoleTextField, "消息")
			if diff := pill.X + pill.W/2 - editor.X - editor.W/2; diff < -2 || diff > 2 || pill.Y+pill.H > editor.Y {
				t.Fatalf("misplaced indicator %+v editor %+v", pill, editor)
			}
			if calls.Load() != 0 {
				t.Fatal("collapse submitted a decision")
			}
			f.click(t, "待审批（1）")
			f.Frame()
			settle()
			f.click(t, tc.button)
			f.wait(t, func() bool { _, ok := f.Find("提交失败，请重试。"); return ok })
			f.click(t, tc.button)
			f.wait(t, func() bool {
				if len(f.pane.snapshot.Approvals) > 0 {
					return false
				}
				for _, m := range f.pane.store.Snapshot().Messages {
					if m.ApprovalCard != nil && m.ApprovalCard.Token == "review123" {
						return m.ApprovalCard.Status == tc.status
					}
				}
				return false
			})
			if tc.allow {
				if rows := f.pane.ui.rows; len(rows) != 1 || rows[0].message == nil || rows[0].message.Kind != "tool" || f.HasText("已允许执行命令") || f.HasText("复制命令") {
					t.Fatalf("approval left a duplicate row: %q", f.Texts())
				}
				f.receive("message.create", "result", map[string]any{"kind": "tool_result", "tool_batch_id": "tool", "tool_call_id": "exec1", "content": "command output", "state": "done"})
				f.click(t, "exec")
				f.Advance(time.Second)
				if !f.HasText("command output") || f.HasText("查看审批请求") {
					t.Fatalf("unexpected tool result: %q", f.Texts())
				}
			} else if !f.HasText("已拒绝执行命令") {
				t.Fatal("missing denial feedback")
			}
			if f.pane.reviewToken != "" || f.HasText("允许一次") {
				t.Fatal("decision controls stayed open")
			}
			f.snapshot(t, "approval-result-"+tc.button)
			if calls.Load() != 2 {
				t.Fatal("unexpected decision count")
			}
		})
	}
}

func TestApprovalCardsAndRemoteResolution(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.ready(t)
	request := func(id string, expiry time.Time) {
		f.receive("message.create", id, map[string]any{
			"kind": "approval", "approval": map[string]any{
				"token": id, "command": "echo " + id, "expires_at": expiry.UnixMilli(),
			},
		})
	}
	f.SetDark(true)
	request("old", time.Now().Add(-time.Minute))
	if _, ok := f.Find("审批已过期"); !ok {
		t.Fatalf("expired approval: %q", f.Texts())
	}
	request("first", time.Now().Add(time.Minute))
	request("second", time.Now().Add(time.Minute))
	f.snapshot(t, "approval-dark")
	if f.HasText("echo second") {
		t.Fatal("second request appeared before the first was decided")
	}
	if _, ok := f.Find("echo first"); !ok {
		t.Fatalf("first request displaced: %q", f.Texts())
	}
	f.click(t, "收起")
	f.Frame()
	f.snapshot(t, "collapsed-dark")
	if !f.HasText("待审批（2）") {
		t.Fatalf("missing queue count: %q", f.Texts())
	}
	f.click(t, "待审批（2）")
	f.Frame()
	f.receive("approval.resolved", "result1", map[string]any{"token": "first", "status": "approved"})
	if f.HasText("echo first") || f.HasText("已允许执行命令") {
		t.Fatal("remote approval left a receipt")
	}
	if _, ok := f.Find("echo second"); !ok {
		t.Fatalf("missing second request: %q", f.Texts())
	}
	f.receive("approval.resolved", "result2", map[string]any{"token": "second", "status": "cancelled"})
	if _, ok := f.Find("允许一次"); ok {
		t.Fatal("cancelled request still actionable")
	}
}

func TestCustomComposerSlots(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.ready(t)
	f.pane.ComposerSlots = func(*ui.Context) composer.Slots {
		return composer.Slots{
			Key: "upload", Label: "Upload",
			AboveInput: func(c *ui.Context, collapse func()) {
				if ui.Button(c, "Hide upload").Clicked() {
					collapse()
				}
			},
			BottomSheet: func(c *ui.Context, collapse func()) { ui.Text(c, "Upload details") },
			Collapsed: func(c *ui.Context, expand func()) {
				if ui.Button(c, "Show upload").Clicked() {
					expand()
				}
			},
		}
	}
	f.Frame()
	f.click(t, "Hide upload")
	f.Frame()
	f.receive("message.create", "prompt", map[string]any{"kind": "approval", "approval": map[string]any{"token": "test", "command": "echo test"}})
	if f.HasText("Show upload") || !f.HasText("允许一次") {
		t.Fatal("pending item did not take priority")
	}
	f.receive("approval.resolved", "result", map[string]any{"token": "test", "status": "cancelled"})
	f.click(t, "Show upload")
	f.Frame()
	if !f.HasText("Hide upload") {
		t.Fatal("original slot did not reopen")
	}
	f.pane.phone = true
	f.Frame()
	f.Advance(2 * time.Second)
	if !f.HasText("Upload details") || f.HasText("Hide upload") {
		t.Fatal("wrong content in mobile slot")
	}
}

func TestInputHistory(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.ready(t)
	f.click(t, "消息")
	for i, text := range []string{"第一条", "第二条"} {
		f.Type(text)
		f.Key(0, ui.KeyEnter)
		f.checkFrame(t, text)
		f.wait(t, func() bool {
			return !f.pane.input.sending && len(f.pane.snapshot.Messages) == 2*(i+1)
		})
	}
	check := func(key ui.Key, want string) {
		t.Helper()
		f.Key(0, key)
		if got := f.pane.input.Draft().String(); got != want {
			t.Fatalf("after %v got %q, want %q", key, got, want)
		}
	}
	f.Type("草稿")
	f.Key(0, ui.KeyLeft)
	check(ui.KeyUp, "第二条")
	f.Type("改")
	check(ui.KeyUp, "第一条")
	check(ui.KeyUp, "第一条")
	check(ui.KeyDown, "第二条改")
	check(ui.KeyDown, "草稿")
	f.Type("原")
	check(ui.KeyDown, "草原稿")
	f.Key(ui.Shift, ui.KeyEnter)
	f.Type("下一行")
	check(ui.KeyUp, "草原稿\n下一行")
	check(ui.KeyUp, "第二条")
	check(ui.KeyDown, "草原稿\n下一行")
}
