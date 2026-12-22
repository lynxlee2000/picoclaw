package stage

import (
	"crypto/sha256"
	"encoding/binary"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/locales"
)

// Only a non-MCP document explicitly paused by the user can be persisted.
// The opaque Gateway revision prevents a recycled component ID from loading
// another session's preview. A hidden view is released, not left executing.
type preview struct {
	revision        string
	frozen, loading bool
	image           ui.ImageSource
}

func thumbnailID(revision string) uint64 {
	b := sha256.Sum256([]byte(revision))
	return binary.BigEndian.Uint64(b[:8])
}
func (h *Controller) freeze(key string, v *mygo.WebView, d document, p *preview, dark bool) {
	if p.loading || h.store == nil || h.store.Thumbnails == nil {
		return
	}
	p.loading = true
	cache := h.store.Thumbnails
	go func() {
		data, e := v.CapturePage()
		if e == nil {
			e = cache.Put(key, thumbnailID(d.revision), dark, data)
		}
		h.win.Update(func() {
			current, ok := h.Protocol.docFor(d.page)
			if !ok || current.token != d.token {
				return
			}
			p.loading = false
			if e != nil {
				h.notice = locales.StageError()
				return
			}
			p.frozen = true
			h.release(key)
		})
	}()
}
func (h *Controller) preview(c *ui.Context, key string, p *preview, dark bool) {
	if p.image == nil && !p.loading && h.store != nil && h.store.Thumbnails != nil {
		p.loading = true
		rev := p.revision
		go func() {
			data := h.store.Thumbnails.Read(key, thumbnailID(rev), dark)
			img, e := ui.DecodeImage(data)
			h.win.Update(func() {
				if p.revision == rev {
					p.loading = false
					if e == nil {
						p.image = img
					}
				}
			})
		}()
	}
	if p.image != nil {
		ui.Image(c, p.image).Fit(ui.Contain).FillWidth().Height(c.Theme().Rem(12))
	}
	if ui.Button(c, locales.In(c.Locale()).StageActivate()).Clicked() {
		p.frozen = false
		p.image = nil
	}
}
