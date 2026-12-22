package stage

import (
	"os"

	"github.com/egoist/mygo"

	"github.com/sipeed/picoclaw/app/locales"
)

func (h *Controller) exportView(wv *mygo.WebView, source string, ext string) {
	var b []byte
	var err error
	switch ext {
	case "png":
		b, err = wv.CapturePage()
	case "pdf":
		b, err = wv.Page().PrintToPDF(mygo.PDFOptions{})
	default:
		b = []byte(source)
	}
	h.saveExport(b, ext, err)
}
func (h *Controller) saveExport(b []byte, ext string, err error) {
	if err == nil {
		var f *os.File
		f, err = os.CreateTemp("", "surface-*."+ext)
		if err == nil {
			defer os.Remove(f.Name())
			_, err = f.Write(b)
			if e := f.Close(); err == nil {
				err = e
			}
			if err == nil {
				_, err = mygo.Dialog.SaveCopy(f.Name(), "surface."+ext)
			}
		}
	}
	if err != nil && h.win != nil {
		h.win.Update(func() { h.notice = locales.StageError() })
	}
}
