package stage

import (
	"encoding/json"
	"errors"
	"net/url"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/store"
	native "github.com/sipeed/picoclaw/app/internal/ui/genui"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/genui"
)

const (
	maxInlineViews = 3
	mobile         = runtime.GOOS == "ios" || runtime.GOOS == "android"
	defaultInlineH = float32(340)
)

type streamPayload struct {
	Kind   string `json:"kind"`
	Source string `json:"source"`
}

var (
	appEvent    = mygo.NewEvent[json.RawMessage]("mcp-response")
	themeEvent  = mygo.NewEvent[palette]("canvas-theme")
	streamEvent = mygo.NewEvent[streamPayload]("canvas-stream")
)

type Controller struct {
	sendFix     func(string) <-chan store.Result[string]
	capturing   int
	errors      map[string]string
	Protocol    Protocol
	store       *store.AppStore
	win         *mygo.Window
	view        *mygo.WebView
	viewMu      sync.Mutex
	liveViews   map[*mygo.WebView]bool
	slots       map[string]*inlineSlot // Persisted across ui.List row recycling
	inline      map[string]*inlineSlot // Only slots with a live WebView
	inlineOrder []string
	session     uint64
	source      bool
	id, notice  string
	state       native.State
}

func New(s *store.AppStore) *Controller {
	h := &Controller{
		store:     s,
		errors:    map[string]string{},
		liveViews: make(map[*mygo.WebView]bool),
		slots:     make(map[string]*inlineSlot),
		inline:    make(map[string]*inlineSlot),
	}
	if s != nil {
		s.SetAppReply(func(id string, rev uint64, response json.RawMessage) {
			for _, page := range h.Protocol.appPages(id, rev) {
				_ = appEvent.EmitPage(page, response)
			}
		})
	}
	h.sendFix = func(message string) <-chan store.Result[string] {
		return s.SendChatRequestAsync(client.ChatRequest{Content: message})
	}
	h.Protocol.send = func(e genui.ClientEvent) error { _, err := s.SendGenUIEvent(e); return err }
	h.Protocol.onExpand = func(d document) {
		if h.win != nil {
			h.win.Update(func() {
				if current, ok := h.Protocol.docFor(d.page); ok && current.token == d.token {
					s.OpenStage(d.item.InstanceID, 0)
				}
			})
		}
	}
	h.Protocol.onResize = func(d document, height float32) {
		if h.win != nil {
			h.win.Update(func() { h.resizeInline(d, height) })
		}
	}
	return h
}

func (h *Controller) resizeInline(d document, height float32) {
	// A queued resize can outlive the document that sent it.
	if current, ok := h.Protocol.docFor(d.page); !d.inline || !ok || current.token != d.token {
		return
	}
	if slot := h.inline[d.item.InstanceID]; slot != nil {
		slot.height = height
	}
}

func webOptions() mygo.WebViewOptions {
	return mygo.WebViewOptions{Transparent: true, Page: mygo.PageOptions{Untrusted: true}}
}

func inlineWebOptions(kind genui.CanvasKind) mygo.WebViewOptions {
	options := webOptions()
	options.ScrollToContainer = kind != genui.CanvasHTML
	return options
}

func external(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.User == nil && u.Hostname() != "" && (u.Scheme == "https" || u.Scheme == "http") && ui.SafeToOpen(raw)
}

func (h *Controller) trackView(v *mygo.WebView) {
	if v == nil {
		return
	}
	h.viewMu.Lock()
	if h.liveViews == nil {
		h.liveViews = make(map[*mygo.WebView]bool)
	}
	h.liveViews[v] = true
	h.viewMu.Unlock()
}

func (h *Controller) destroyView(v *mygo.WebView) {
	if v == nil {
		return
	}
	h.viewMu.Lock()
	live := h.liveViews[v]
	delete(h.liveViews, v)
	if live {
		v.Destroy()
	}
	h.viewMu.Unlock()
}

var errViewDestroyed = errors.New("webview destroyed")

func (h *Controller) captureView(v *mygo.WebView) ([]byte, error) {
	h.viewMu.Lock()
	defer h.viewMu.Unlock()
	if v == nil || !h.liveViews[v] {
		return nil, errViewDestroyed
	}
	return v.CapturePage()
}

func (h *Controller) printViewPDF(v *mygo.WebView) ([]byte, error) {
	h.viewMu.Lock()
	defer h.viewMu.Unlock()
	if v == nil || !h.liveViews[v] {
		return nil, errViewDestroyed
	}
	return v.Page().PrintToPDF(mygo.PDFOptions{})
}

func (d document) allows(raw string) bool {
	if d.page == nil {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != d.scheme() || u.User != nil || u.Host != d.item.InstanceID {
		return false
	}
	if u.Path == d.path() {
		return true
	}
	return d.scheme() == "mcpapp" && u.Path == d.framePath()
}

func (h *Controller) confirm(raw string) {
	if !external(raw) {
		return
	}
	go func() {
		r, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: h.win, Message: locales.StageExternal(), Detail: raw, Buttons: []string{locales.StageCancel(), locales.StageVisit()}})
		if err == nil && r.Button == 1 {
			_ = mygo.Shell.OpenExternal(raw)
		}
	}()
}

func (h *Controller) wirePageGuards(page *mygo.Page) {
	page.OnWillNavigate(func(e *mygo.NavigateEvent) {
		d, ok := h.Protocol.docFor(page)
		if ok && d.allows(e.URL) {
			return
		}
		e.PreventDefault()
		if e.UserInitiated {
			h.confirm(e.URL)
		}
	})
	page.SetWindowOpenHandler(func(r mygo.WindowOpenRequest) *mygo.WindowOptions {
		if r.UserInitiated {
			h.confirm(r.URL)
		}
		return nil
	})
}

func (h *Controller) Attach(win *mygo.Window) error {
	h.win = win
	h.Protocol.copyText = func(text string) {
		win.Update(func() { mygo.Clipboard.WriteText(text); h.notice = locales.StageCopied() })
	}

	h.Protocol.onError = func(d document, msg string) {
		win.Update(func() {
			if cur, ok := h.Protocol.docFor(d.page); ok && cur.token == d.token {
				h.errors[d.token] = msg
			}
		})
	}
	return nil
}
func (h *Controller) attachStage() error {
	win := h.win
	v, err := win.NewWebView(webOptions())
	if err != nil {
		return err
	}
	h.trackView(v)
	h.view = v
	page := v.Page()
	h.wirePageGuards(page)
	page.OnDidFinishLoad(func() {
		d := h.Protocol.current()
		if !d.allows(page.URL()) || d.streaming || h.store.Thumbnails == nil {
			return
		}
		time.AfterFunc(250*time.Millisecond, func() {
			if h.Protocol.current().token != d.token {
				return
			}
			b, err := h.captureView(v)
			if err == nil && h.Protocol.current().token == d.token && h.Protocol.current().theme.Dark == d.theme.Dark && h.store.Thumbnails.Put(d.item.InstanceID, d.item.Revision, d.theme.Dark, b) == nil {
				win.Invalidate()
			}
		})
	})
	return nil
}

func (h *Controller) ConsumeStageRequest(wide bool) { h.store.ConsumeStageRequest(wide) }
func (h *Controller) ActiveID() string              { i, _ := h.store.StageItem(); return i.InstanceID }

func (h *Controller) Suspend() {
	if h.Protocol.current().page != nil {
		delete(h.errors, h.Protocol.current().token)
		h.Protocol.set(document{})
		h.view.Page().LoadHTML("<!doctype html>", "")
	}
}

func (h *Controller) Close() { h.Suspend(); h.store.OpenStage("", 0); h.id = ""; h.source = false }

// Reset runs on the UI dispatcher when the active conversation changes.
func (h *Controller) Reset() {
	h.session++
	for _, slot := range h.inline {
		h.release(slot, false)
	}
	clear(h.inline)
	clear(h.slots)
	h.inlineOrder = nil
	h.Protocol.set(document{})
	if h.view != nil {
		h.destroyView(h.view)
		h.view = nil
	}
	clear(h.errors)
	h.id, h.notice, h.source = "", "", false
	h.state = native.State{}
}
