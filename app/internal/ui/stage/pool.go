package stage

import (
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/genui"
)

type inlineSlot struct {
	tools             bool
	frozen            bool
	snapshot          ui.ImageSource
	svg               *ui.SVG
	parsedRev         uint64
	parsed            bool
	key               string
	view              *mygo.WebView
	scrollToContainer bool
	height            float32
	sourceMode        bool
	selectedRev       uint64
	streaming         bool
	loadedRev         uint64
	loadedID          string
	lastChunk         string
	dark              bool
}

func (h *Controller) touchInline(key string) {
	h.inlineOrder = slices.DeleteFunc(h.inlineOrder, func(k string) bool { return k == key })
	h.inlineOrder = append(h.inlineOrder, key)
}

func (h *Controller) evictInlineIfNeeded() {
	limit := maxInlineViews
	if mobile {
		limit = 1
	}
	for len(h.inlineOrder) >= limit {
		victimIdx := 0
		// Keep active previews mounted when scrolling through history.
		for idx, k := range h.inlineOrder {
			if s := h.inline[k]; s != nil && !s.streaming {
				victimIdx = idx
				break
			}
		}
		victimKey := h.inlineOrder[victimIdx]
		h.inlineOrder = append(h.inlineOrder[:victimIdx], h.inlineOrder[victimIdx+1:]...)
		if s := h.inline[victimKey]; s != nil {
			h.release(s, !s.streaming)
			delete(h.inline, victimKey)
		}
	}
}

// Freeze before detaching the OS view. Capture and PNG decoding may block.
func (h *Controller) release(s *inlineSlot, freeze bool) {
	v := s.view
	s.view = nil
	s.frozen = freeze
	if v == nil {
		return
	}
	page := v.Page()
	d, _ := h.Protocol.docFor(page)
	delete(h.errors, d.token)
	h.Protocol.remove(page)
	if !freeze {
		h.destroyView(v)
		return
	}
	id, rev, dark := s.loadedID, s.loadedRev, s.dark
	win, cache := h.win, h.store.Thumbnails
	h.capturing++
	go func() {
		b, err := h.captureView(v)
		h.destroyView(v)
		win.Update(func() { h.capturing-- })
		if err != nil {
			return
		}
		if cache != nil && cache.Put(id, rev, dark, b) == nil {
			win.Invalidate()
			return
		}
		img, _ := ui.DecodeImage(b)
		win.Update(func() {
			if s.frozen && s.loadedRev == rev && s.dark == dark {
				s.snapshot = img
			}
		})
	}()
}
func inlineLimit(doc *genui.CanvasDoc) int {
	if doc.MaxHeight > 0 {
		return min(680, doc.MaxHeight)
	}
	return 640
}
func inlineHeight(doc *genui.CanvasDoc, h float32) float32 {
	return max(120, min(float32(inlineLimit(doc)), h))
}
func staticSVG(doc *genui.CanvasDoc) *ui.SVG {
	if doc.Kind != genui.CanvasSVG || doc.Interactive {
		return nil
	}
	lower := strings.ToLower(doc.Source)
	for _, tag := range []string{"<animate", "<foreignobject", "<script", "<set", "@keyframes", "var("} {
		if strings.Contains(lower, tag) {
			return nil
		}
	}
	svg, err := ui.ParseSVG([]byte(doc.Source))
	if err != nil || len(svg.Unsupported()) > 0 {
		return nil
	}
	return svg
}
func (h *Controller) prepareSlot(s *inlineSlot, item genui.Item, streaming bool, t *ui.Theme) {
	if !streaming && (!s.parsed || s.parsedRev != item.Revision) {
		s.parsed, s.parsedRev = true, item.Revision
		s.height = defaultInlineH
		s.svg = staticSVG(item.Canvas)
		s.frozen, s.snapshot = false, nil
	}
	static := s.svg != nil && !streaming
	options := inlineWebOptions(item.Canvas.Kind)
	if s.view != nil && (static || s.scrollToContainer != options.ScrollToContainer) {
		h.release(s, false)
		delete(h.inline, s.key)
		h.inlineOrder = slices.DeleteFunc(h.inlineOrder, func(k string) bool { return k == s.key })
	}
	if static {
		s.streaming = false
		return
	}
	if s.frozen {
		return
	}
	if s.view == nil && h.win != nil {
		if h.capturing > 0 {
			return
		}
		h.evictInlineIfNeeded()
		if h.capturing > 0 {
			return
		}
		options.BackgroundColor = surfaceHex(t.Surface)
		v, err := h.win.NewWebView(options)
		if err != nil {
			return
		}
		h.trackView(v)
		s.view = v
		s.scrollToContainer = options.ScrollToContainer
		s.loadedID = ""
		h.wirePageGuards(v.Page())
	}
	if s.view != nil {
		h.inline[s.key] = s
		h.touchInline(s.key)
	}
}

func (h *Controller) syncInline(slot *inlineSlot, item genui.Item, streaming bool, t *ui.Theme) {
	if slot.view == nil {
		return
	}
	_, pal := theme.Build(t.Dark)
	page := slot.view.Page()
	if streaming {
		if !slot.streaming || slot.loadedID != item.InstanceID {
			d := h.replaceInline(document{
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
		if item.Canvas.Source != slot.lastChunk {
			slot.lastChunk = item.Canvas.Source
			d, _ := h.Protocol.docFor(page)
			d.item = item
			h.Protocol.put(d)
			_ = streamEvent.EmitPage(page, streamPayload{Kind: string(item.Canvas.Kind), Source: item.Canvas.Source})
		}
		return
	}
	if slot.streaming || slot.loadedID != item.InstanceID || slot.loadedRev != item.Revision {
		d := h.replaceInline(document{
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

func (h *Controller) replaceInline(d document) document {
	if prev, ok := h.Protocol.docFor(d.page); ok {
		delete(h.errors, prev.token)
	}
	return h.Protocol.put(d)
}

// Prune retires a removed card or a preview superseded by its commit.
func (h *Controller) Prune(id string) {
	if slot := h.inline[id]; slot != nil {
		h.release(slot, false)
		delete(h.inline, id)
		h.inlineOrder = slices.DeleteFunc(h.inlineOrder, func(key string) bool { return key == id })
	}
	delete(h.slots, id)
}
