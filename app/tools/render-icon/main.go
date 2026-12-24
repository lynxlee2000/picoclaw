// Run from app with go run -tags goolm ./tools/render-icon.
package main

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"os"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/resources"
)

func write(path string, img image.Image) {
	f, err := os.Create(path)
	if err != nil {
		log.Fatal(err)
	}
	if err = png.Encode(f, img); err != nil {
		log.Fatal(err)
	}
	if err = f.Close(); err != nil {
		log.Fatal(err)
	}
}
func main() {
	mark := ui.MustParseSVG(resources.Mark)
	// iOS App Icons must be full-bleed opaque squares; MyGo composites
	// transparent corners onto white, which leaves white edges inside the
	// system squircle mask when the source SVG is pre-rounded.
	icon := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	draw.Draw(icon, icon.Bounds(), &image.Uniform{color.RGBA{0x70, 0x56, 0xE8, 0xff}}, image.Point{}, draw.Src)
	draw.Draw(icon, icon.Bounds(), mark.Image(1024, 1024, nil), image.Point{}, draw.Over)
	write("resources/icon.png", icon)
	// Leave space for the Android adaptive icon mask and parallax.
	fg := image.NewRGBA(image.Rect(0, 0, 1080, 1080))
	draw.Draw(fg, image.Rect(180, 180, 900, 900), mark.Image(720, 720, nil), image.Point{}, draw.Src)
	write("resources/adaptive.png", fg)
}
