package stage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	native "github.com/sipeed/picoclaw/app/internal/ui/surface"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/a2ui"
)

type Controller struct {
	Protocol Protocol
	store    *store.AppStore
	win      *mygo.Window

	views  map[string]*mygo.WebView
	notice string
	state  native.State
}

func New(s *store.AppStore) *Controller {
	h := &Controller{store: s, views: map[string]*mygo.WebView{}}
	if s != nil {
		h.Protocol.send = s.SendAction
		s.SetAppReply(h.Protocol.reply)
	}
	return h
}
func webOptions() mygo.WebViewOptions {
	return mygo.WebViewOptions{Transparent: true, Page: mygo.PageOptions{Untrusted: true}}
}
func external(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.User == nil && u.Hostname() != "" && (u.Scheme == "https" || u.Scheme == "http") && ui.SafeToOpen(raw)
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

func (h *Controller) Attach(win *mygo.Window) error { h.win = win; return nil }
func (h *Controller) ActiveID() string {
	if i := h.store.StageItem(); i != nil {
		return i.SurfaceID
	}
	return ""
}
func (h *Controller) release(key string) {
	if v := h.views[key]; v != nil {
		delete(h.views, key)
		h.Protocol.remove(v.Page())
		v.Destroy()
	}
}
func (h *Controller) Suspend() {
	for k := range h.views {
		if strings.HasPrefix(k, "stage:") {
			h.release(k)
		}
	}
}
func (h *Controller) Close() { h.Suspend(); h.store.OpenStage(""); h.state = native.State{} }
func (h *Controller) Reset() {
	for k := range h.views {
		h.release(k)
	}
	h.state = native.State{}
}
func (h *Controller) Prune(id string) {
	for k, v := range h.views {
		if d, ok := h.Protocol.docFor(v.Page()); ok && d.surface == id {
			h.release(k)
		}
	}
}

var dataEvent = mygo.NewEvent[json.RawMessage]("surface-data")

func (h *Controller) RenderWeb(c *ui.Context, item *a2ui.Surface, component a2ui.Component, stage bool, write func(string, any)) {
	id, _ := component["id"].(string)
	kind, _ := component["component"].(string)
	key := item.SurfaceID + "\x00" + id
	if stage {
		key = "stage:" + key
	} else {
		key = "inline:" + key
	}
	box := ui.Column(c.Key(key)).FillWidth()
	initial := float32(340)
	if kind != "McpApp" {
		if h, ok := component["height"].(float64); ok && h > 0 {
			initial = float32(min(900, max(48, h)))
		} else if kind == "Mermaid" {
			initial = 180

		}
	}
	height := ui.Local(box, "height", func() float32 { return initial })
	if h.win == nil {
		if kind != "McpApp" {
			ui.Text(c, resourceText(component)).Font("monospace").Selectable()
			return
		}
		ui.Text(c, locales.In(c.Locale()).StageError())
		return
	}
	paused := ui.Local(box, "preview", func() preview { return preview{revision: item.Revision} })
	if paused.revision != item.Revision {
		*paused = preview{revision: item.Revision}
		*height = initial
	}
	if paused.frozen {
		h.preview(c, key, paused, c.Theme().Dark)
		return
	}
	v := h.views[key]
	if v == nil {
		if len(h.views) >= 8 && !stage || len(h.views) >= 12 {
			ui.Text(c, locales.In(c.Locale()).StageError()).Role(ui.RoleAlert)
			return
		}
		var err error
		v, err = h.win.NewWebView(webOptions())
		if err != nil {
			ui.Text(c, err.Error()).Role(ui.RoleAlert)
			return
		}
		h.views[key] = v

		h.wirePageGuards(v.Page())
	}
	box.OnUnmount(func() {
		if h.views[key] == v {
			h.release(key)
		}
	})
	page := v.Page()
	d, _ := h.Protocol.docFor(page)
	data, _ := json.Marshal(component["boundData"])
	if d.revision != item.Revision || d.source != resourceText(component) || kind != "McpApp" && d.dark != c.Theme().Dark {
		d = document{page: page, dark: c.Theme().Dark, revision: item.Revision, kind: kind, id: id, surface: item.SurfaceID, source: resourceText(component), allowed: map[string]bool{}, paths: map[string]string{}, data: data}
		csp, _ := component["csp"].(map[string]any)
		for name, dst := range map[string]*[]string{"connectDomains": &d.connect, "resourceDomains": &d.resources} {
			raw, _ := csp[name].([]any)
			for _, x := range raw {
				if origin, ok := x.(string); ok {
					*dst = append(*dst, origin)
				}
			}
		}
		tools, _ := component["allowedTools"].([]any)
		for _, tool := range tools {
			if name, ok := tool.(string); ok {
				d.allowed[name] = true
			}
		}
		config, _ := component["data"].(map[string]any)
		paths, _ := config["paths"].(map[string]any)
		for key, path := range paths {
			if ptr, ok := path.(string); ok {
				d.paths[key] = ptr
			}
		}
		d.resize = func(v float32) {
			h.win.Update(func() {
				if cur, ok := h.Protocol.docFor(page); ok && cur.token == d.token {
					*height = v
				}
			})
		}
		d.write = func(path string, value any) {
			h.win.Update(func() {
				if cur, ok := h.Protocol.docFor(page); ok && cur.token == d.token {
					write(path, value)
				}
			})
		}
		d = h.Protocol.put(d)
		if e := page.LoadURL(d.url()); e != nil {
			h.notice = fmt.Sprint(e)
		}
	} else if !bytes.Equal(d.data, data) {
		d.data = data
		h.Protocol.put(d)
		_ = dataEvent.EmitPage(page, data)
	}
	source := ui.Local(box, "source", func() bool { return false })
	box.Children(func() {
		if *source && kind != "McpApp" {
			ui.Scroll(c).FillWidth().Height(*height).Children(func() { ui.Text(c, d.source).Font("monospace").Selectable() })
		} else {
			ui.WebView(c, v).FillWidth().Height(*height)
		}
		ui.Row(c).Wrap().Children(func() {
			if kind != "McpApp" && ui.Button(c, locales.In(c.Locale()).StageSource()).Clicked() {
				*source = !*source
			}
			if ui.Button(c, locales.In(c.Locale()).StageReload()).Clicked() {
				h.release(key)
				return
			}
			if kind != "McpApp" && h.store != nil && h.store.Thumbnails != nil && ui.Button(c, locales.In(c.Locale()).StagePreview()).Disabled(paused.loading).Clicked() {
				h.freeze(key, v, d, paused, c.Theme().Dark)
			}
			if ui.Button(c, "PNG").Clicked() {
				go h.exportView(v, d.source, "png")
			}
			if ui.Button(c, "PDF").Clicked() {
				go h.exportView(v, d.source, "pdf")
			}
			if kind != "McpApp" && ui.Button(c, "↓").Clicked() {
				go h.exportView(v, d.source, map[string]string{"Html": "html", "Mermaid": "mmd"}[kind])
			}
		})
	})
}
