package surface

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/utils"

	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/mp3"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/netimage"
	"github.com/egoist/mygo/ui/video"
	"github.com/sipeed/picoclaw/app/locales"
)

// The same dial and redirect policy applies to all remote catalog media.
// Neither the Gateway client nor the platform player's network stack should
// handle arbitrary model-provided URLs.
var publicMedia = sync.OnceValue(func() *http.Client {
	client, err := utils.CreateSafeHTTPClient(utils.SafeHTTPClientOptions{Timeout: 30 * time.Second, MaxRedirects: 5})
	if err != nil {
		return nil
	}
	netimage.SetClient(client)
	return client
})

func assetURL(raw string) string {
	if safeURL(raw) == "" || utils.ValidateSafeHTTPURL(raw, nil, nil) != nil || publicMedia() == nil {
		return ""
	}
	return raw
}

type mediaPlayer interface {
	Play()
	Pause()
	Playing() bool
	Position() time.Duration
	Duration() time.Duration
	Seek(time.Duration)
	Close()
}

func decodeMedia(data []byte, audioOnly bool) mediaPlayer {
	// OpenData on Apple platforms assumes an MP4 container. Use the same
	// audio decoders as chat attachments before trying the system codecs.
	if audioOnly {
		if p, err := audio.OpenStream(bytes.NewReader(data)); err == nil {
			return p
		}
	}
	p, err := video.OpenData(data)
	if err != nil {
		return nil
	}
	return p
}

func openMedia(ctx context.Context, raw string, read MediaReader, audioOnly bool) mediaPlayer {
	if strings.HasPrefix(raw, "/pico/media/") && read != nil {
		b, err := read(ctx, raw)
		if err != nil || ctx.Err() != nil {
			return nil
		}
		return decodeMedia(b, audioOnly)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil
	}
	res, err := publicMedia().Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	const limit = 32 << 20
	if res.StatusCode != http.StatusOK || res.ContentLength > limit {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(b) > limit || ctx.Err() != nil {
		return nil
	}
	return decodeMedia(b, audioOnly)
}
func (r renderer) source(c *ui.Context, raw string) ui.ImageSource {
	if r.o.ReadOnly {
		return nil
	}
	if strings.HasPrefix(raw, "/pico/media/") && r.o.Media != nil {
		return r.gatewayImage(c, raw)
	}
	u := assetURL(raw)
	if u == "" {
		return nil
	}
	if r.o.ImageSource != nil {
		return r.o.ImageSource(u)
	}
	img, _ := netimage.Load(c, u, netimage.Options{MaxSide: 1600})
	return img
}
func (r renderer) asset(c *ui.Context, n *node) {
	w, t := n.w, r.t
	switch n.Type {
	case "Graphic":
		bounds, shapes := n.s("viewBox"), list(n.p["elements"])
		if w.last != bounds || !reflect.DeepEqual(w.shapes, shapes) {
			w.last, w.shapes = bounds, shapes
			w.svg, w.ratio = graphic(bounds, shapes)
		}
		if w.svg != nil {
			ui.Image(c, w.svg).FillWidth().Height(float32(min(900, max(24, num(n.p["height"], float64(min(t.Rem(18), r.width/w.ratio))))))).Fit(ui.Contain)
		} else {
			ui.Text(c, locales.In(c.Locale()).StageError()).Role(ui.RoleAlert)
		}
	case "Image":
		img := r.source(c, n.s("url"))
		ratio := map[string]float32{"1:1": 1, "21:9": 21.0 / 9, "4:3": 4.0 / 3}[n.s("ratio")]
		if ratio == 0 {
			ratio = 16.0 / 9
		}
		radius := float32(num(n.p["radius"], float64(t.Radius)))
		if img == nil {
			ui.Row(c).FillWidth().Height(t.Rem(5)).Background(t.SurfaceHover).Radius(radius).Center().Gap(t.Space(2)).Children(func() {
				drawIcon(c, "image", t.TextMuted)
				ui.Text(c, cmp.Or(n.s("description"), locales.In(c.Locale()).ChatPreviewUnavailable())).TextColor(t.TextMuted)
			})
		} else {
			fit := ui.Cover
			if n.s("fit") == "contain" {
				fit = ui.Contain
			} else if n.s("fit") == "fill" {
				fit = ui.FillBox
			}
			if ui.ButtonBase(c).Label(n.s("description")).FillWidth().Children(func() {
				ui.Image(c, img).FillWidth().Height(min(t.Rem(24), max(48, r.width/ratio))).Radius(radius).Fit(fit)
			}).Clicked() {
				w.open = true
			}
			ui.Modal(c, &w.open, func() {
				_, h := c.Size()
				ui.Image(c, img).FillWidth().Height(.65 * h).Fit(ui.Contain)
				if ui.Button(c, "×").Clicked() {
					w.open = false
				}
			})
		}
	case "Video", "AudioPlayer":
		r.media(c, n)
	}
	if n.s("caption") != "" {
		ui.Text(c, n.s("caption")).FontSize(t.Rem(.86)).TextColor(t.TextMuted)
	}
}

type playback struct {
	player mediaPlayer
	ready  chan mediaPlayer
	cancel context.CancelFunc
	failed bool
}

func (p *playback) close() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	if p.player != nil {
		p.player.Close()
		p.player = nil
	}
}
func (r renderer) media(c *ui.Context, n *node) {
	if r.o.ReadOnly {
		ui.Text(c, n.s("description"))
		return
	}
	u := n.s("url")
	if !strings.HasPrefix(u, "/pico/media/") || r.o.Media == nil {
		u = assetURL(u)
	}
	if u == "" {
		label := locales.In(c.Locale()).ChatVideoUnavailable()
		if n.Type == "AudioPlayer" {
			label = locales.In(c.Locale()).ChatAudioUnavailable()
		}
		ui.Text(c, label).TextColor(r.t.TextMuted)
		return
	}
	box := ui.Column(c.Key(u)).FillWidth().Gap(6)
	p := ui.Local(box, "player", func() playback { return playback{} })
	box.OnUnmount(p.close)
	box.Children(func() {
		if p.ready != nil {
			select {
			case p.player = <-p.ready:
				p.failed = p.player == nil
				if stream, ok := p.player.(*audio.Player); ok {
					stream.Play()
				}
				p.ready = nil
			default:
				ui.Spinner(c)
				c.After(50 * time.Millisecond)
				return
			}
		}
		label := locales.In(c.Locale()).ChatVideoPlay()
		if n.Type == "AudioPlayer" {
			label = locales.In(c.Locale()).ChatAudioPlay()
		}
		videoPlayer, system := p.player.(*ui.VideoPlayer)
		if p.player != nil && (!system || videoPlayer.Err() == nil) {
			if system {
				h := r.t.Rem(13)
				if n.Type == "AudioPlayer" {
					h = 1
				}
				ui.Video(c, videoPlayer).FillWidth().Height(h).Fit(ui.Contain)
			}
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				if p.player.Playing() {
					pause := locales.In(c.Locale()).ChatVideoPause()
					if n.Type == "AudioPlayer" {
						pause = locales.In(c.Locale()).ChatAudioPause()
					}
					if ui.Button(c, "Ⅱ").Label(pause).MinHeight(44).MinWidth(44).Clicked() {
						p.player.Pause()
					}
					c.After(250 * time.Millisecond)
				} else if ui.Button(c, "▶").Label(label).MinHeight(44).MinWidth(44).Clicked() {
					p.player.Play()
				}
				pos, duration := p.player.Position(), p.player.Duration()
				if duration > 0 {
					seconds := pos.Seconds()
					if ui.Slider(c, &seconds, 0, duration.Seconds()).Grow(1).MinWidth(0).Changed() {
						p.player.Seek(time.Duration(seconds * float64(time.Second)))
					}
				}
				ui.Text(c, fmt.Sprintf("%d:%02d", pos/time.Minute, pos/time.Second%60)).FontFeatures("tnum")
			})
			return
		}
		if img := r.source(c, n.s("posterUrl")); img != nil {
			ui.Image(c, img).FillWidth().Height(r.t.Rem(10)).Fit(ui.Cover)
		}

		if p.failed || p.player != nil {
			if ui.Button(c, "↗ "+label).Clicked() {
				r.open(c, u)
			}
			return
		}
		if ui.Button(c, "▶ "+label).MinHeight(44).Clicked() {
			ready := make(chan mediaPlayer)
			ctx, cancel := context.WithCancel(context.Background())
			p.ready, p.cancel = ready, cancel
			audioOnly := n.Type == "AudioPlayer"
			go func() {
				player := openMedia(ctx, u, r.o.Media, audioOnly)
				select {
				case ready <- player:
				case <-ctx.Done():
					if player != nil {
						player.Close()
					}
				}
			}()
			c.Invalidate()
		}
	})
}
func (r renderer) code(c *ui.Context, n *node) {
	w := n.w
	editable := yes(n.p["editable"]) && n.s("path") != ""
	writable := editable && !r.o.ReadOnly
	if n.Type == "Code" {
		code, lang := n.s("code"), n.s("language")
		if editable {
			code = str(n.value())
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, cmp.Or(n.s("title"), str(n.Accessibility["label"]), lang, "Code")).Grow(1).Bold()
			if ui.Button(c, "⧉").Label(locales.In(c.Locale()).MessageCopy()).Clicked() {
				c.WriteClipboard(code)
			}
		})
		if w.code == nil {
			w.code = &editor.State{Buffer: editor.NewBuffer(code), FitContent: true, SoftWrap: true, LineNumbers: editor.LineNumbersOn}
			w.text = code
		}
		if w.last != lang {
			w.code.Buffer.SetLanguage(editor.LanguageNamed(lang))
			w.last = lang
		}
		if w.text != code {
			w.code.Buffer.Reset(code)
			w.text = code
		}
		w.code.ReadOnly, w.code.NoActiveLine = !writable, !writable
		editor.View(c, w.code).FillWidth()
		if writable {
			r.commitBuffer(c, n, w.code.Buffer)
		}
		return
	}
	before, after := n.s("before"), n.s("after")
	if d := n.s("diff"); d != "" {
		var oldText, newText strings.Builder
		for _, line := range strings.Split(d, "\n") {
			if strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ") || strings.HasPrefix(line, "@@") {
				continue
			}
			x := line
			if len(line) > 0 && strings.ContainsRune(" +-", rune(line[0])) {
				x = line[1:]
			}
			if !strings.HasPrefix(line, "+") {
				oldText.WriteString(x + "\n")
			}
			if !strings.HasPrefix(line, "-") {
				newText.WriteString(x + "\n")
			}
		}
		before, after = oldText.String(), newText.String()
	}
	if editable {
		after = str(n.value())
	}
	// Display short snippets as lines. Preserve real EOF changes and editable buffers.
	if !editable && before != "" && after != "" && !strings.ContainsAny(before, "\r\n") && !strings.ContainsAny(after, "\r\n") {
		before += "\n"
		after += "\n"
	}
	if w.diff == nil {
		w.last, w.text = before, after
		w.diff = &editor.DiffState{Old: editor.NewBuffer(before), New: editor.NewBuffer(after), FitContent: true, Wrap: true}
	}
	if w.last != before {
		w.diff.Old.Reset(before)
		w.last = before
	}
	if w.text != after {
		w.diff.New.Reset(after)
		w.text = after
	}
	w.diff.Editable = writable
	w.diff.Layout = editor.DiffUnified
	if n.s("mode") == "split" && r.width >= r.t.Rem(32) {
		w.diff.Layout = editor.DiffSplit
	}
	editor.DiffView(c, w.diff).FillWidth()
	if writable {
		r.commitBuffer(c, n, w.diff.New)
	}
}

func (r renderer) commitBuffer(c *ui.Context, n *node, b *editor.Buffer) {
	if !b.Modified() {
		return
	}
	var text strings.Builder
	b.WriteTo(&text) // Preserve the original line endings.
	n.w.text = text.String()
	b.MarkSaved()
	r.change(c, n, n.s("path"), n.w.text)
}

type MediaReader func(context.Context, string) ([]byte, error)
type imageLoad struct {
	result chan ui.ImageSource
	image  ui.ImageSource
	cancel context.CancelFunc
}

func (r renderer) gatewayImage(c *ui.Context, path string) ui.ImageSource {
	// Retire the transfer on unmount or connection change. No credentials or
	// authenticated images enter the shared netimage cache.
	box := ui.Box(c.Key(r.o.Item.Revision+"|"+path)).Absolute().Size(0, 0)
	load := ui.Local(box, "resource", func() imageLoad {
		ctx, cancel := context.WithCancel(context.Background())
		ch := make(chan ui.ImageSource, 1)
		read := r.o.Media
		go func() {
			data, e := read(ctx, path)
			var img ui.ImageSource
			if e == nil && ctx.Err() == nil {
				img, _ = ui.DecodeImage(data)
			}
			ch <- img
		}()
		return imageLoad{result: ch, cancel: cancel}
	})
	box.OnUnmount(load.cancel)
	if load.result != nil {
		select {
		case load.image = <-load.result:
			load.result = nil
		default:
			c.After(40 * time.Millisecond)
		}
	}
	return load.image
}
