package attachment

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/gif"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func solidGIF(t *testing.T, w, h, delay int, colors ...color.RGBA) []byte {
	t.Helper()
	g := &gif.GIF{Config: image.Config{Width: w, Height: h}}
	for _, col := range colors {
		f := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{col})
		g.Image = append(g.Image, f)
		g.Delay = append(g.Delay, delay)
		g.Disposal = append(g.Disposal, gif.DisposalNone)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func closeColor(a, b color.RGBA) bool {
	diff := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	return diff(a.R, b.R) <= 8 && diff(a.G, b.G) <= 8 && diff(a.B, b.B) <= 8 && diff(a.A, b.A) <= 8
}

func waitForPixelColor(t *testing.T, tt *ui.Tester, x, y int, want color.RGBA) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := tt.Image().RGBAAt(x, y); closeColor(got, want) {
			return
		}
		tt.Advance(40 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, tt.Image().RGBAAt(x, y), want)
}

func TestDecodePictureAnimatedGIFPlaysInCardViewerAndStrip(t *testing.T) {
	red := color.RGBA{R: 220, G: 30, B: 30, A: 255}
	green := color.RGBA{R: 30, G: 200, B: 50, A: 255}
	data := solidGIF(t, 80, 60, 10, red, green)

	cardPic, err := DecodePicture(data, 1024)
	if err != nil {
		t.Fatal(err)
	}
	defer cardPic.Close()
	if !cardPic.Animated() {
		t.Fatal("multi-frame GIF decoded as static bitmap")
	}

	thumbPic, err := DecodePicture(data, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer thumbPic.Close()
	if !thumbPic.Animated() {
		t.Fatal("multi-frame GIF thumbnail decoded as static bitmap")
	}
	if w, h := thumbPic.Size(); w != 64 || h != 48 {
		t.Fatalf("scaled GIF thumbnail size = %dx%d, want 64x48", w, h)
	}

	thumb := Thumbnail("anim-thumb.gif", thumbPic)
	var viewer Viewer
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
			ImageCard(c.Key("card"), ImageCardProps{
				Label:   "anim-card.gif",
				Picture: cardPic,
			})
			Strip(c, []Preview{thumb}, Options{})
		})
		viewer.View(c, ViewerLabels{Title: "Preview", Close: "Close"})
	}, 400, 320)
	tt.Frame()

	cardNode, ok := tt.AccessByRole(ui.RoleButton, "anim-card.gif")
	if !ok {
		t.Fatal("missing inline GIF image card")
	}
	cx := int(cardNode.Bounds.X + cardNode.Bounds.W/2)
	cy := int(cardNode.Bounds.Y + cardNode.Bounds.H/2)
	if got := tt.Image().RGBAAt(cx, cy); !closeColor(got, red) {
		t.Fatalf("inline GIF initial frame color = %v, want %v", got, red)
	}

	thumbNode, ok := tt.AccessByRole(ui.RoleImage, "anim-thumb.gif")
	if !ok {
		t.Fatal("missing GIF thumbnail tile")
	}
	tx := int(thumbNode.Bounds.X + thumbNode.Bounds.W/2)
	ty := int(thumbNode.Bounds.Y + thumbNode.Bounds.H/2)
	if got := tt.Image().RGBAAt(tx, ty); !closeColor(got, red) {
		t.Fatalf("thumbnail GIF initial frame color = %v, want %v", got, red)
	}

	// Both inline card and thumbnail advance from red -> green -> red (looping).
	waitForPixelColor(t, tt, cx, cy, green)
	waitForPixelColor(t, tt, tx, ty, green)
	waitForPixelColor(t, tt, cx, cy, red)

	// Full-screen preview viewer also plays the animated GIF and closes cleanly.
	done := make(chan struct{}, 1)
	viewerItem := Preview{
		Label: "anim-viewer.gif",
		Load: func(context.Context) (Content, error) {
			p, err := DecodePicture(data, 2560)
			return Content{Picture: p}, err
		},
	}
	viewer.Show(context.Background(), viewerItem, func(fn func()) {
		fn()
		select {
		case done <- struct{}{}:
		default:
		}
	})
	<-done
	tt.Frame()
	if !viewer.content.Picture.Animated() {
		t.Fatal("viewer loaded animated GIF as static bitmap")
	}
	// Center of the 400x320 tester sits inside the modal image area.
	vx, vy := 200, 175
	waitForPixelColor(t, tt, vx, vy, green)
	waitForPixelColor(t, tt, vx, vy, red)

	viewer.Close()
	tt.Frame()
	if viewer.open {
		t.Fatal("viewer stayed open after Close")
	}
}

func TestDecodePictureSingleFrameGIFIsStatic(t *testing.T) {
	blue := color.RGBA{R: 40, G: 80, B: 220, A: 255}
	data := solidGIF(t, 40, 30, 10, blue)

	pic, err := DecodePicture(data, 1024)
	if err != nil {
		t.Fatal(err)
	}
	defer pic.Close()
	if pic.Animated() {
		t.Fatal("single-frame GIF should decode as static bitmap")
	}
	if !pic.Valid() {
		t.Fatal("single-frame GIF produced invalid picture")
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ImageCard(c, ImageCardProps{Label: "static.gif", Picture: pic})
	}, 200, 160)
	tt.Frame()
	if tt.FramePending() {
		t.Fatal("static single-frame GIF kept scheduling animation frames")
	}
}

func TestDecodePictureTruncatedGIF(t *testing.T) {
	red := color.RGBA{R: 220, G: 30, B: 30, A: 255}
	green := color.RGBA{R: 30, G: 200, B: 50, A: 255}
	blue := color.RGBA{R: 30, G: 60, B: 220, A: 255}

	three := solidGIF(t, 16, 16, 10, red, green, blue)
	// Cut off inside the 3rd frame so 2 whole frames remain.
	pic, err := DecodePicture(three[:len(three)-6], 1024)
	if err != nil {
		t.Fatal(err)
	}
	defer pic.Close()
	if !pic.Animated() {
		t.Fatal("truncated GIF with two whole frames should still animate")
	}

	// Cut off inside the 2nd frame of a 2-frame GIF so only 1 whole frame remains.
	two := solidGIF(t, 16, 16, 10, red, green)
	if frames, _, ok := inspectGIF(two[:len(two)-6]); !ok || frames != 1 {
		t.Fatalf("inspectGIF(truncated 2-frame) = (%d, %v), want (1, true)", frames, ok)
	}
}

func TestInspectGIFFrameBudget(t *testing.T) {
	// Synthesize a GIF header with huge frame dimensions that exceed the animated
	// pixel budget without allocating real pixel data.
	var buf bytes.Buffer
	buf.WriteString("GIF89a")
	buf.Write([]byte{0x00, 0x10, 0x00, 0x10, 0x00, 0x00, 0x00}) // 4096x4096 logical screen, no GCT
	for range 10 {
		buf.WriteByte(0x2c)
		buf.Write([]byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x10, 0x00, 0x10, 0x00}) // 4096x4096 frame
		buf.WriteByte(0x02)                                                     // LZW min code size
		buf.WriteByte(0x00)                                                     // empty sub-block terminator
	}
	buf.WriteByte(0x3b)

	frames, pixels, ok := inspectGIF(buf.Bytes())
	if !ok || frames <= 1 || pixels <= maxAnimatedGIFPixels {
		t.Fatalf("inspectGIF bomb = (frames=%d, pixels=%d, ok=%v)", frames, pixels, ok)
	}
}
