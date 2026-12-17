package attachment

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	maxImagePixels       = 32_000_000
	maxAnimatedGIFFrames = 2000
	maxAnimatedGIFPixels = 128_000_000
)

// Picture holds a decoded image: either a static bitmap or a looping animated
// player (such as an animated GIF). Call Close when discarding it.
type Picture struct {
	Bitmap *ui.Bitmap
	Player *ui.VideoPlayer
}

// Valid reports whether p holds a renderable bitmap or video player.
func (p Picture) Valid() bool {
	return p.Bitmap != nil || p.Player != nil
}

// Animated reports whether p plays multiple frames over time.
func (p Picture) Animated() bool {
	return p.Player != nil
}

// Size returns the picture's pixel dimensions.
func (p Picture) Size() (int, int) {
	if p.Player != nil {
		return p.Player.Size()
	}
	if p.Bitmap != nil {
		return p.Bitmap.Size()
	}
	return 0, 0
}

// Element builds the MyGo image or video element for p.
func (p Picture) Element(c *ui.Context) ui.Element {
	if p.Player != nil {
		return ui.Video(c, p.Player)
	}
	return ui.Image(c, p.Bitmap)
}

// Close stops background decoding when p holds an animated player.
func (p Picture) Close() {
	if p.Player != nil {
		p.Player.Close()
	}
}

// DecodePicture validates decoded dimensions against decompression bombs before
// decoding static images to a scaled bitmap or multi-frame GIFs to a looping
// video player bounded by maxEdge.
func DecodePicture(data []byte, maxEdge int) (Picture, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxImagePixels/cfg.Height {
		return Picture{}, errors.New("image cannot be previewed")
	}
	if format == "gif" {
		if frames, totalPixels, ok := inspectGIF(data); ok && frames > 1 &&
			frames <= maxAnimatedGIFFrames && totalPixels <= maxAnimatedGIFPixels {
			if dec, err := ui.NewGIFDecoder(data); err == nil {
				if maxEdge > 0 && (cfg.Width > maxEdge || cfg.Height > maxEdge) {
					dec = &scaledVideoDecoder{base: dec, maxEdge: maxEdge}
				}
				if player, err := ui.NewVideoPlayer(dec); err == nil {
					player.SetLoop(true).SetMuted(true)
					return Picture{Player: player}, nil
				}
			}
		}
	}
	bitmap, err := ui.DecodeBitmapScaled(data, maxEdge)
	if err != nil {
		return Picture{}, err
	}
	return Picture{Bitmap: bitmap}, nil
}

// inspectGIF scans GIF block headers to count whole frames and total paletted
// pixels without fully decompressing LZW streams.
func inspectGIF(data []byte) (frames int, totalPixels uint64, ok bool) {
	if len(data) < 13 || (!bytes.HasPrefix(data, []byte("GIF87a")) && !bytes.HasPrefix(data, []byte("GIF89a"))) {
		return 0, 0, false
	}
	i := 13
	if data[10]&0x80 != 0 {
		gct := 3 << (data[10]&7 + 1)
		if i+gct > len(data) {
			return 0, 0, false
		}
		i += gct
	}
	for i < len(data) {
		switch data[i] {
		case 0x3b:
			return frames, totalPixels, frames > 0
		case 0x21:
			if i+2 > len(data) {
				return frames, totalPixels, frames > 0
			}
			j := skipGIFSubBlocks(data, i+2)
			if j < 0 {
				return frames, totalPixels, frames > 0
			}
			i = j
		case 0x2c:
			if i+10 > len(data) {
				return frames, totalPixels, frames > 0
			}
			fw := uint64(binary.LittleEndian.Uint16(data[i+5 : i+7]))
			fh := uint64(binary.LittleEndian.Uint16(data[i+7 : i+9]))
			packed := data[i+9]
			j := i + 10
			if packed&0x80 != 0 {
				lct := 3 << (packed&7 + 1)
				if j+lct > len(data) {
					return frames, totalPixels, frames > 0
				}
				j += lct
			}
			if j >= len(data) {
				return frames, totalPixels, frames > 0
			}
			next := skipGIFSubBlocks(data, j+1)
			if next < 0 {
				return frames, totalPixels, frames > 0
			}
			frames++
			totalPixels += fw * fh
			if frames > maxAnimatedGIFFrames || totalPixels > maxAnimatedGIFPixels {
				return frames, totalPixels, true
			}
			i = next
		default:
			return frames, totalPixels, frames > 0
		}
	}
	return frames, totalPixels, frames > 0
}

func skipGIFSubBlocks(data []byte, i int) int {
	for i < len(data) {
		n := int(data[i])
		i++
		if n == 0 {
			return i
		}
		if i+n > len(data) {
			return -1
		}
		i += n
	}
	return -1
}

type scaledVideoDecoder struct {
	base    ui.VideoDecoder
	maxEdge int
	scratch *image.RGBA
	buf     *image.RGBA
}

func (d *scaledVideoDecoder) Next() (ui.VideoFrame, error) {
	f, err := d.base.Next()
	if err != nil {
		return ui.VideoFrame{}, err
	}
	f.Image = d.scale(f.Image)
	return f, nil
}

func (d *scaledVideoDecoder) Rewind() error {
	return d.base.Rewind()
}

func (d *scaledVideoDecoder) Duration() time.Duration {
	if dur, ok := d.base.(interface{ Duration() time.Duration }); ok {
		return dur.Duration()
	}
	return 0
}

func (d *scaledVideoDecoder) scale(img image.Image) image.Image {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if d.maxEdge <= 0 || sw <= 0 || sh <= 0 || (sw <= d.maxEdge && sh <= d.maxEdge) {
		return img
	}
	w, h := d.maxEdge, d.maxEdge
	if sw > sh {
		h = max(sh*d.maxEdge/sw, 1)
	} else {
		w = max(sw*d.maxEdge/sh, 1)
	}
	src, ok := img.(*image.RGBA)
	if !ok {
		if d.scratch == nil || d.scratch.Rect.Dx() != sw || d.scratch.Rect.Dy() != sh {
			d.scratch = image.NewRGBA(image.Rect(0, 0, sw, sh))
		}
		draw.Draw(d.scratch, d.scratch.Rect, img, b.Min, draw.Src)
		src = d.scratch
		b = src.Bounds()
	}
	if d.buf == nil || d.buf.Rect.Dx() != w || d.buf.Rect.Dy() != h {
		d.buf = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	for y := range h {
		y0 := b.Min.Y + y*sh/h
		y1 := max(b.Min.Y+(y+1)*sh/h, y0+1)
		for x := range w {
			x0 := b.Min.X + x*sw/w
			x1 := max(b.Min.X+(x+1)*sw/w, x0+1)
			var r, g, bl, a int
			for sy := y0; sy < y1; sy++ {
				row := src.Pix[src.PixOffset(x0, sy):]
				for sx := range x1 - x0 {
					off := sx * 4
					r += int(row[off])
					g += int(row[off+1])
					bl += int(row[off+2])
					a += int(row[off+3])
				}
			}
			n := (x1 - x0) * (y1 - y0)
			half := n / 2
			off := d.buf.PixOffset(x, y)
			d.buf.Pix[off] = byte((r + half) / n)
			d.buf.Pix[off+1] = byte((g + half) / n)
			d.buf.Pix[off+2] = byte((bl + half) / n)
			d.buf.Pix[off+3] = byte((a + half) / n)
		}
	}
	return d.buf
}
