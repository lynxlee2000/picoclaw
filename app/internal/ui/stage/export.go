package stage

import (
	"bytes"
	"image/color"
	"image/png"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/genui"
)

func (h *Controller) exportView(wv *mygo.WebView, i genui.Item, ext string) {
	var b []byte
	var err error
	switch ext {
	case "png":
		b, err = h.captureView(wv)
	case "pdf":
		b, err = h.printViewPDF(wv)
	default:
		b = []byte(i.Canvas.Source)
	}
	h.saveExport(b, ext, err)
}
func (h *Controller) exportSVG(svg *ui.SVG, dark bool, ink ui.Color) {
	w, hgt := svg.Size()
	scale := 1600 / max(w, hgt, 1)
	var out bytes.Buffer
	img := svg.WithDark(dark).Image(max(1, int(w*scale)), max(1, int(hgt*scale)), color.NRGBA{R: ink.R, G: ink.G, B: ink.B, A: 255})
	err := png.Encode(&out, img)
	h.saveExport(out.Bytes(), "png", err)
}
func (h *Controller) saveExport(b []byte, ext string, err error) {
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
