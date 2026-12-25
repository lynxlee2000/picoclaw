package icons

import (
	"bytes"
	"crypto/sha256"
	"image"
	"sync"

	"github.com/egoist/mygo/ui"
)

const (
	maxLogoPixels = 16_000_000
	maxLogoEdge   = 128
	maxLogoCache  = 128
)

var (
	logoCacheMu sync.RWMutex
	logoCache   = map[[32]byte]ui.ImageSource{}
	logoOrder   = make([][32]byte, 0, maxLogoCache)
)

// DecodeLogo decodes a skill logo (SVG or raster bitmap) into a reusable MyGo
// ImageSource. Results are cached by content hash so Settings and Composer
// share decoded logos without repeating work.
func DecodeLogo(data []byte) ui.ImageSource {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil
	}
	sum := sha256.Sum256(trimmed)
	logoCacheMu.RLock()
	if cached, ok := logoCache[sum]; ok {
		logoCacheMu.RUnlock()
		return cached
	}
	logoCacheMu.RUnlock()

	var img ui.ImageSource
	head := trimmed
	if len(head) > 512 {
		head = head[:512]
	}
	lower := bytes.ToLower(head)
	if bytes.HasPrefix(lower, []byte("<svg")) || (bytes.HasPrefix(lower, []byte("<?xml")) && bytes.Contains(bytes.ToLower(trimmed), []byte("<svg"))) {
		if svg, err := ui.ParseSVG(trimmed); err == nil {
			img = svg
		}
	} else {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(trimmed))
		if err == nil && cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= maxLogoPixels/cfg.Height {
			if bmp, err := ui.DecodeBitmapScaled(trimmed, maxLogoEdge); err == nil {
				img = bmp
			}
		}
	}

	if img != nil {
		logoCacheMu.Lock()
		if _, exists := logoCache[sum]; !exists {
			if len(logoCache) >= maxLogoCache && len(logoOrder) > 0 {
				oldest := logoOrder[0]
				copy(logoOrder, logoOrder[1:])
				logoOrder = logoOrder[:len(logoOrder)-1]
				delete(logoCache, oldest)
			}
			logoCache[sum] = img
			logoOrder = append(logoOrder, sum)
		}
		logoCacheMu.Unlock()
	}
	return img
}

// DrawLogoTile paints a decoded logo inside a rounded tile with consistent
// proportions across Settings rows, detail headers and composer pickers.
func DrawLogoTile(c *ui.Context, logo ui.ImageSource, size float32, bg, ink ui.Color) ui.Element {
	return ui.Box(c).Size(size, size).Shrink(0).Radius(size * .3).Clip().Center().Background(bg).Children(func() {
		if _, isSVG := logo.(*ui.SVG); isSVG {
			ui.Image(c, logo).Size(size*.68, size*.68).Fit(ui.Contain).TextColor(ink)
		} else {
			ui.Image(c, logo).Fill().Fit(ui.Contain)
		}
	})
}
