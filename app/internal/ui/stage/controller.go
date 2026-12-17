package stage

import (
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	native "github.com/sipeed/picoclaw/app/internal/ui/genui"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/genui"
)

const (
	maxInlineViews     = 4
	defaultInlineH     = float32(340)
	streamPushInterval = 140 * time.Millisecond
)

type streamPayload struct {
	Kind   string `json:"kind"`
	Source string `json:"source"`
}

var (
	themeEvent  = mygo.NewEvent[palette]("canvas-theme")
	streamEvent = mygo.NewEvent[streamPayload]("canvas-stream")
)

type inlineSlot struct {
	key         string
	view        *mygo.WebView
	height      float32
	sourceMode  bool
	selectedRev uint64
	streaming   bool
	loadedRev   uint64
	loadedID    string
	lastChunk   string
	lastPush    time.Time
	dark        bool
}

type Controller struct {
	Protocol    Protocol
	store       *store.AppStore
	win         *mygo.Window
	view        *mygo.WebView
	inline      map[string]*inlineSlot
	inlineOrder []string
	source      bool
	id, notice  string
	state       native.State
}

func New(s *store.AppStore) *Controller {
	h := &Controller{
		store:  s,
		inline: make(map[string]*inlineSlot),
	}
	h.Protocol.send = func(e genui.ClientEvent) error { _, err := s.SendGenUIEvent(e); return err }
	h.Protocol.onResize = func(page *mygo.Page, height float32) {
		if h.win == nil {
			return
		}
		h.win.Update(func() {
			for _, slot := range h.inline {
				if slot.view != nil && slot.view.Page() == page {
					if abs32(slot.height-height) >= 4 {
						slot.height = height
					}
					return
				}
			}
		})
	}
	return h
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func webOptions() mygo.WebViewOptions {
	return mygo.WebViewOptions{Transparent: true, Page: mygo.PageOptions{Untrusted: true}}
}

func inlineWebOptions(bg string) mygo.WebViewOptions {
	return mygo.WebViewOptions{
		Transparent:       true,
		ScrollToContainer: true,
		BackgroundColor:   bg,
		Page:              mygo.PageOptions{Untrusted: true},
	}
}

func external(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.User == nil && u.Hostname() != "" && (u.Scheme == "https" || u.Scheme == "http") && ui.SafeToOpen(raw)
}

func (d document) allows(raw string) bool {
	if d.page == nil {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "canvas" && u.User == nil && u.Host == d.item.InstanceID && u.Path == d.path()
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
	v, err := win.NewWebView(webOptions())
	if err != nil {
		return err
	}
	h.view = v
	h.Protocol.copyText = func(text string) {
		win.Update(func() { mygo.Clipboard.WriteText(text); h.notice = locales.StageCopied() })
	}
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
			b, err := v.CapturePage()
			if err == nil && h.Protocol.current().token == d.token && h.store.Thumbnails.Put(d.item.InstanceID, d.item.Revision, b) == nil {
				win.Invalidate()
			}
		})
	})
	return nil
}

func (h *Controller) ActiveID() string { i, _ := h.store.StageItem(); return i.InstanceID }

func (h *Controller) Suspend() {
	if h.Protocol.current().page != nil {
		h.Protocol.set(document{})
		h.view.Page().LoadHTML("<!doctype html>", "")
	}
}

func (h *Controller) Close() { h.Suspend(); h.store.OpenStage("", 0); h.id = ""; h.source = false }

func (h *Controller) touchInline(key string) {
	h.inlineOrder = slices.DeleteFunc(h.inlineOrder, func(k string) bool { return k == key })
	h.inlineOrder = append(h.inlineOrder, key)
}

func (h *Controller) evictInlineIfNeeded() {
	for len(h.inlineOrder) >= maxInlineViews {
		victimIdx := 0
		// Prefer evicting old streaming preview slots before live committed canvases.
		for idx, k := range h.inlineOrder {
			if s := h.inline[k]; s != nil && s.streaming {
				victimIdx = idx
				break
			}
		}
		victimKey := h.inlineOrder[victimIdx]
		h.inlineOrder = append(h.inlineOrder[:victimIdx], h.inlineOrder[victimIdx+1:]...)
		if s := h.inline[victimKey]; s != nil {
			if s.view != nil {
				h.Protocol.remove(s.view.Page())
				s.view.Destroy()
			}
			delete(h.inline, victimKey)
		}
	}
}

func (h *Controller) ensureInlineSlot(key string, streaming bool, t *ui.Theme) *inlineSlot {
	if s, ok := h.inline[key]; ok {
		h.touchInline(key)
		return s
	}
	// Seamlessly adopt a finished streaming preview WebView so commit keeps
	// the measured height and avoids allocating a second OS WebView.
	if !streaming {
		for idx := len(h.inlineOrder) - 1; idx >= 0; idx-- {
			oldKey := h.inlineOrder[idx]
			if old := h.inline[oldKey]; old != nil && old.streaming {
				delete(h.inline, oldKey)
				h.inlineOrder = append(h.inlineOrder[:idx], h.inlineOrder[idx+1:]...)
				old.key = key
				h.inline[key] = old
				h.touchInline(key)
				return old
			}
		}
	}
	s := &inlineSlot{key: key, height: defaultInlineH, dark: t.Dark}
	if h.win != nil {
		h.evictInlineIfNeeded()
		wv, err := h.win.NewWebView(inlineWebOptions(surfaceHex(t.Surface)))
		if err == nil {
			s.view = wv
			h.wirePageGuards(wv.Page())
		}
	}
	h.inline[key] = s
	h.touchInline(key)
	return s
}

func (h *Controller) syncInline(slot *inlineSlot, item genui.Item, streaming bool, t *ui.Theme) {
	if slot.view == nil {
		return
	}
	_, pal := theme.Build(t.Dark)
	page := slot.view.Page()
	if streaming {
		if !slot.streaming || slot.loadedID != item.InstanceID {
			d := h.Protocol.put(document{
				page:      page,
				item:      item,
				theme:     colors(t, pal),
				inline:    true,
				streaming: true,
			})
			slot.streaming = true
			slot.loadedID = item.InstanceID
			slot.loadedRev = item.Revision
			slot.lastChunk = item.Canvas.Source
			slot.lastPush = time.Now()
			slot.dark = t.Dark
			_ = slot.view.SetBackgroundColor(surfaceHex(t.Surface))
			_ = page.LoadURL(d.url())
			return
		}
		if slot.dark != t.Dark {
			slot.dark = t.Dark
			d, _ := h.Protocol.docFor(page)
			d.theme = colors(t, pal)
			h.Protocol.put(d)
			_ = slot.view.SetBackgroundColor(surfaceHex(t.Surface))
			_ = themeEvent.EmitPage(page, d.theme)
		}
		if item.Canvas.Source != slot.lastChunk && time.Since(slot.lastPush) >= streamPushInterval {
			slot.lastChunk = item.Canvas.Source
			slot.lastPush = time.Now()
			d, _ := h.Protocol.docFor(page)
			d.item = item
			h.Protocol.put(d)
			_ = streamEvent.EmitPage(page, streamPayload{Kind: string(item.Canvas.Kind), Source: item.Canvas.Source})
		}
		return
	}
	if slot.streaming || slot.loadedID != item.InstanceID || slot.loadedRev != item.Revision {
		d := h.Protocol.put(document{
			page:      page,
			item:      item,
			theme:     colors(t, pal),
			inline:    true,
			streaming: false,
		})
		slot.streaming = false
		slot.loadedID = item.InstanceID
		slot.loadedRev = item.Revision
		slot.lastChunk = item.Canvas.Source
		slot.dark = t.Dark
		_ = slot.view.SetBackgroundColor(surfaceHex(t.Background))
		_ = page.LoadURL(d.url())
		return
	}
	if slot.dark != t.Dark {
		slot.dark = t.Dark
		d, _ := h.Protocol.docFor(page)
		d.theme = colors(t, pal)
		h.Protocol.put(d)
		_ = slot.view.SetBackgroundColor(surfaceHex(t.Background))
		_ = themeEvent.EmitPage(page, d.theme)
	}
}

func canvasIconBtn(c *ui.Context, iconName, label string, active, disabled bool) ui.Element {
	t := c.Theme()
	btn := ui.ButtonBase(c).Size(30, 30).Radius(8).Center().Label(label).Tooltip(label).Disabled(disabled)
	col := t.TextMuted
	if disabled {
		col = t.TextMuted.Alpha(.38)
	} else if active {
		col = t.Accent
		btn.Background(t.Accent.Alpha(.12))
	} else if btn.Hovered() {
		col = t.Text
		btn.Background(t.SurfaceHover)
	}
	btn.Children(func() {
		motion.PressScale(btn, icons.Draw(c, iconName, 15, col), 0.9)
	})
	return btn
}

func canvasExportPill(c *ui.Context, label string, build func(*ui.Menu)) ui.Element {
	t := c.Theme()
	btn := ui.ButtonBase(c).Height(30).Padding(0, 10).Radius(8).AlignItems(ui.Center).Label(label).Tooltip(label)
	bg := t.SurfaceHover.Alpha(.72)
	col := t.Text.Alpha(.88)
	if btn.Hovered() {
		bg = t.SurfaceHover
		col = t.Text
	}
	btn.Background(bg).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			icons.Draw(c, "download", 14, col)
			ui.Text(c, label).FontSize(t.Rem(.82)).FontWeight(500).TextColor(col)
			icons.Draw(c, "collapse", 12, t.TextMuted)
		})
	})
	btn.Menu(build)
	return btn
}

// revisionNeighbors returns the previous and next revision numbers around current
// for undo/redo navigation (0 means unavailable).
func revisionNeighbors(history []genui.CanvasRevision, latest, current uint64) (prev, next uint64) {
	if len(history) == 0 {
		return 0, 0
	}
	revs := make([]uint64, 0, len(history)+1)
	for _, v := range history {
		revs = append(revs, v.Revision)
	}
	revs = append(revs, latest)
	for idx, r := range revs {
		if r == current {
			if idx > 0 {
				prev = revs[idx-1]
			}
			if idx+1 < len(revs) {
				next = revs[idx+1]
			}
			return prev, next
		}
	}
	return 0, 0
}

// RenderInline renders a Canvas inside a single unified rounded window
// (integrated sleek icon header + full-bleed edge-to-edge WebView body, zero
// nested borders and zero clunky text buttons).
func (h *Controller) RenderInline(c *ui.Context, item genui.Item, streaming bool, onExpand func()) {
	if item.Canvas == nil {
		return
	}
	t, l := c.Theme(), locales.In(c.Locale())
	if h.notice != "" {
		c.Toast(h.notice)
		h.notice = ""
	}
	slot := h.ensureInlineSlot(item.InstanceID, streaming, t)
	latest := item.Revision
	if !streaming && slot.selectedRev != 0 {
		found := false
		for _, v := range item.History {
			if v.Revision == slot.selectedRev {
				item.Revision = v.Revision
				canvasCopy := v.Canvas
				item.Canvas = &canvasCopy
				found = true
				break
			}
		}
		if !found {
			slot.selectedRev = 0
		}
	}
	prevRev, nextRev := revisionNeighbors(item.History, latest, item.Revision)
	radius := max(float32(14), t.Radius*1.4)

	// Single unified window shell: sleek header bar + full-bleed edge-to-edge body.
	ui.Column(c).FillWidth().MinWidth(0).Radius(radius).Clip().Background(t.Surface).Border(1, t.Border).Children(func() {
		// Integrated 44px header bar.
		ui.Row(c).FillWidth().Height(44).Padding(0, 10, 0, 16).Gap(4).AlignItems(ui.Center).Background(t.Surface).Children(func() {
			title := item.Title
			if title == "" {
				title = "Canvas"
			}
			ui.Text(c, title).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(t.Rem(.88)).FontWeight(550).TextColor(t.Text)
			if streaming {
				ui.Row(c).Gap(6).AlignItems(ui.Center).PaddingRight(4).Children(func() {
					ui.Spinner(c)
					ui.Text(c, l.StageBuilding()).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				})
				return
			}
			if len(item.History) > 0 {
				if canvasIconBtn(c, "undo", fmt.Sprintf("v%d", prevRev), false, prevRev == 0).Clicked() && prevRev != 0 {
					slot.selectedRev = prevRev
				}
				if canvasIconBtn(c, "redo", fmt.Sprintf("v%d", nextRev), false, nextRev == 0).Clicked() && nextRev != 0 {
					if nextRev == latest {
						slot.selectedRev = 0
					} else {
						slot.selectedRev = nextRev
					}
				}
			}
			srcIcon, srcLabel := "code", l.StageSource()
			if slot.sourceMode {
				srcIcon, srcLabel = "eye", l.StagePreview()
			}
			if canvasIconBtn(c, srcIcon, srcLabel, slot.sourceMode, false).Clicked() {
				slot.sourceMode = !slot.sourceMode
			}
			if slot.view != nil && !slot.sourceMode {
				if canvasIconBtn(c, "refresh", l.StageReload(), false, false).Clicked() {
					d, ok := h.Protocol.docFor(slot.view.Page())
					if ok {
						d.token = ""
						h.Protocol.put(d)
					}
					slot.view.Page().Reload()
				}
			}
			if h.win != nil {
				canvasExportPill(c, l.StageExport(), func(m *ui.Menu) {
					ext := map[genui.CanvasKind]string{"html": "html", "svg": "svg", "mermaid": "mmd"}[item.Canvas.Kind]
					for _, x := range []string{ext, "png", "pdf"} {
						if m.Item("." + x).Disabled(x != ext && (slot.sourceMode || slot.view == nil)).Chosen() {
							go h.exportView(slot.view, item, x)
						}
					}
				})
			}
			if onExpand != nil {
				if canvasIconBtn(c, "expand", l.StageFull(), false, false).Clicked() {
					onExpand()
				}
			}
		})

		ui.Divider(c)

		// Full-bleed edge-to-edge viewport (0 extra padding, 0 inner border).
		if slot.sourceMode {
			ui.Scroll(c).FillWidth().MaxHeight(t.Rem(24)).Background(t.Background).Padding(t.Space(3.5)).Children(func() {
				ui.Text(c, item.Canvas.Source).Font("monospace").FontSize(t.Rem(.82)).Selectable()
			})
			return
		}
		if slot.view != nil {
			h.syncInline(slot, item, streaming, t)
			ui.WebView(c, slot.view).FillWidth().Height(slot.height)
			return
		}
		if streaming {
			// Headless / no-WebView fallback while streaming.
			tail := strings.TrimSpace(item.Canvas.Source)
			if len(tail) > 240 {
				tail = "…" + tail[len(tail)-240:]
			}
			if tail != "" {
				ui.Box(c).FillWidth().Padding(t.Space(3)).Background(t.Background).Children(func() {
					ui.Text(c, tail).Font("monospace").FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				})
			}
		}
	})
}

func (h *Controller) show(i genui.Item, t *ui.Theme, p theme.Palette) {
	d := h.Protocol.current()
	if d.item.InstanceID != i.InstanceID || d.item.Revision != i.Revision {
		d = document{page: h.view.Page(), item: i, theme: colors(t, p)}
		h.Protocol.set(d)
		if d.page.LoadURL(d.url()) != nil {
			h.notice = locales.StageError()
		}
	} else if d.theme.Dark != t.Dark {
		d.theme = colors(t, p)
		h.Protocol.set(d)
		_ = themeEvent.EmitPage(d.page, d.theme)
	}
}

func (h *Controller) export(i genui.Item, ext string) {
	h.exportView(h.view, i, ext)
}

func (h *Controller) exportView(wv *mygo.WebView, i genui.Item, ext string) {
	var b []byte
	var err error
	switch ext {
	case "png":
		b, err = wv.CapturePage()
	case "pdf":
		b, err = wv.Page().PrintToPDF(mygo.PDFOptions{})
	default:
		b = []byte(i.Canvas.Source)
	}
	if err == nil {
		var f *os.File
		f, err = os.CreateTemp("", "canvas-*."+ext)
		if err == nil {
			defer os.Remove(f.Name())
			_, err = f.Write(b)
			if e := f.Close(); err == nil {
				err = e
			}
			if err == nil {
				_, err = mygo.Dialog.SaveCopy(f.Name(), "canvas."+ext)
			}
		}
	}
	if err != nil && h.win != nil {
		h.win.Update(func() { h.notice = locales.StageError() })
	}
}

func (h *Controller) View(c *ui.Context, p theme.Palette, full *bool, closeStage func()) {
	i, rev := h.store.StageItem()
	h.ViewItem(c, p, full, closeStage, i, rev)
}

// ViewItem also lets offline previews use the same isolated Canvas runtime.
func (h *Controller) ViewItem(c *ui.Context, p theme.Palette, full *bool, closeStage func(), i genui.Item, rev uint64) {
	if i.InstanceID == "" {
		return
	}
	if h.id != i.InstanceID {
		h.id = i.InstanceID
		h.source = false
	}
	latest := i.Revision
	for _, v := range i.History {
		if rev == v.Revision {
			i.Revision = v.Revision
			i.Canvas = &v.Canvas
		}
	}
	t, l := c.Theme(), locales.In(c.Locale())
	if h.notice != "" {
		c.Toast(h.notice)
		h.notice = ""
	}
	closed := false
	prevRev, nextRev := revisionNeighbors(i.History, latest, i.Revision)
	ui.Column(c).Fill().Background(p.Surface).Children(func() {
		ui.Row(c).FillWidth().Height(46).AlignItems(ui.Center).Padding(0, 12, 0, 16).Gap(4).Children(func() {
			ui.Text(c.Key(i.InstanceID), i.Title).Transition(ui.ElementTransition{Duration: 160 * time.Millisecond, Enter: &ui.Motion{X: t.Space(2)}}).FontSize(t.Rem(.9)).FontWeight(550).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
			if i.Canvas != nil {
				if len(i.History) > 0 {
					if canvasIconBtn(c, "undo", fmt.Sprintf("v%d", prevRev), false, prevRev == 0).Clicked() && prevRev != 0 {
						h.store.OpenStage(i.InstanceID, prevRev)
					}
					if canvasIconBtn(c, "redo", fmt.Sprintf("v%d", nextRev), false, nextRev == 0).Clicked() && nextRev != 0 {
						if nextRev == latest {
							h.store.OpenStage(i.InstanceID, 0)
						} else {
							h.store.OpenStage(i.InstanceID, nextRev)
						}
					}
				}
				srcIcon, srcLabel := "code", l.StageSource()
				if h.source {
					srcIcon, srcLabel = "eye", l.StagePreview()
				}
				if canvasIconBtn(c, srcIcon, srcLabel, h.source, false).Clicked() {
					h.source = !h.source
				}
				if canvasIconBtn(c, "refresh", l.StageReload(), false, h.source || h.view == nil).Clicked() {
					d := h.Protocol.current()
					d.token = ""
					h.Protocol.set(d)
					h.view.Page().Reload()
				}
				if h.win != nil {
					canvasExportPill(c, l.StageExport(), func(m *ui.Menu) {
						ext := map[genui.CanvasKind]string{"html": "html", "svg": "svg", "mermaid": "mmd"}[i.Canvas.Kind]
						for _, x := range []string{ext, "png", "pdf"} {
							if m.Item("." + x).Disabled(x != ext && (h.source || h.view == nil)).Chosen() {
								go h.export(i, x)
							}
						}
					})
				}
			}
			if canvasIconBtn(c, "x", l.StageClose(), false, false).Clicked() {
				closed = true
				closeStage()
				return
			}
		})
		if closed {
			return
		}
		ui.Divider(c)
		if i.Card != nil {
			h.Suspend()
			h.state.Update(&i)
			ui.Scroll(c).Grow(1).FillWidth().Children(func() {
				native.View(c, &h.state, native.Options{InStage: true, Item: &i, Fallback: i.Fallback, OnAction: func(e genui.ClientEvent) {
					if _, err := h.store.SendGenUIEvent(e); err != nil {
						c.Toast(l.ChatCardExpired())
					}
				}})
			})
			return
		}
		if i.Canvas == nil {
			return
		}
		if h.source || h.view == nil {
			h.Suspend()
			ui.Scroll(c).Grow(1).FillWidth().Padding(t.Space(3.5)).Children(func() { ui.Text(c, i.Canvas.Source).Font("monospace").FontSize(t.Rem(.82)).Selectable() })
			return
		}
		h.show(i, t, p)
		ui.WebView(c, h.view).FillWidth().Grow(1)
	})
}
