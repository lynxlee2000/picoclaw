package genui

import (
	"cmp"
	"fmt"
	"html"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/netimage"
	"github.com/egoist/mygo/ui/video"
	"github.com/sipeed/picoclaw/app/locales"
	model "github.com/sipeed/picoclaw/pkg/genui"
)

func assetURL(raw string) string {
	u := model.LinkURL(raw)
	if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
		return u
	}
	return ""
}
func (r renderer) source(c *ui.Context, raw string) ui.ImageSource {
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
func elements(b *strings.Builder, items []any) {
	for _, x := range items {
		m := obj(x)
		tag := str(m["tag"])
		fmt.Fprintf(b, "<%s", tag)
		for _, k := range slices.Sorted(maps.Keys(m)) {
			if k != "tag" && k != "text" && k != "children" {
				fmt.Fprintf(b, " %s=\"%s\"", k, html.EscapeString(str(m[k])))
			}
		}
		b.WriteString(">")
		b.WriteString(html.EscapeString(str(m["text"])))
		elements(b, list(m["children"]))
		fmt.Fprintf(b, "</%s>", tag)
	}
}
func (r renderer) asset(c *ui.Context, n *node) {
	w, t := n.w, r.t
	switch n.Type {
	case "Graphic":
		if w.svg == nil {
			doc := model.CardDoc{Root: model.Node{Type: "Graphic", Props: n.p}}
			if doc.Validate() != nil {
				return
			}
			var b strings.Builder
			fmt.Fprintf(&b, "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"%s\">", n.s("viewBox"))
			elements(&b, list(n.p["elements"]))
			b.WriteString("</svg>")
			w.svg, _ = ui.ParseSVG([]byte(b.String()))
		}
		if w.svg != nil {
			dim := strings.Fields(n.s("viewBox"))
			ratio := num(dim[2], 1) / num(dim[3], 1)
			ui.Image(c, w.svg).FillWidth().Height(min(t.Rem(18), max(24, r.width/float32(ratio)))).Fit(ui.Contain)
		}
	case "Image":
		img := r.source(c, n.s("url"))
		ratio := map[string]float32{"1:1": 1, "21:9": 21.0 / 9, "4:3": 4.0 / 3}[n.s("ratio")]
		if ratio == 0 {
			ratio = 16.0 / 9
		}
		radius := float32(num(n.p["radius"], float64(t.Radius)))
		if img == nil {
			ui.Box(c).FillWidth().AspectRatio(ratio).Background(t.SurfaceHover).Radius(radius).Center().Children(func() { ui.Text(c, n.s("alt")) })
		} else {
			fit := ui.Cover
			if n.s("fit") == "contain" {
				fit = ui.Contain
			} else if n.s("fit") == "fill" {
				fit = ui.FillBox
			}
			if ui.ButtonBase(c).Label(n.s("alt")).FillWidth().Children(func() { ui.Image(c, img).FillWidth().AspectRatio(ratio).Radius(radius).Fit(fit) }).Clicked() {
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
	case "Media":
		r.media(c, n)
	}
	if n.s("caption") != "" {
		ui.Text(c, n.s("caption")).FontSize(t.Rem(.86)).TextColor(t.TextMuted)
	}
}

type playback struct {
	player *ui.VideoPlayer
	ready  chan *ui.VideoPlayer
	stop   chan struct{}
	failed bool
}

func (p *playback) close() {
	if p.stop != nil {
		close(p.stop)
		p.stop = nil
	}
	if p.player != nil {
		p.player.Close()
		p.player = nil
	}
}
func (r renderer) media(c *ui.Context, n *node) {
	u := assetURL(n.s("url"))
	if u == "" {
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
				p.ready = nil
			default:
				ui.Spinner(c)
				c.After(50 * time.Millisecond)
				return
			}
		}
		if p.player != nil && p.player.Err() == nil {
			h := r.t.Rem(13)
			if n.s("kind") == "audio" {
				h = 1
			}
			ui.Video(c, p.player).FillWidth().Height(h).Fit(ui.Contain)
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				if p.player.Playing() {
					if ui.Button(c, "Ⅱ").Clicked() {
						p.player.Pause()
					}
					c.After(250 * time.Millisecond)
				} else if ui.Button(c, "▶").Clicked() {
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
		if img := r.source(c, n.s("poster")); img != nil {
			ui.Image(c, img).FillWidth().Height(r.t.Rem(10)).Fit(ui.Cover)
		}
		if p.failed || p.player != nil {
			if ui.Button(c, "↗ "+n.s("kind")).Clicked() {
				r.open(c, u)
			}
			return
		}
		if ui.Button(c, "▶ "+n.s("kind")).Clicked() {
			ready, stop := make(chan *ui.VideoPlayer), make(chan struct{})
			p.ready, p.stop = ready, stop
			go func() {
				player, _ := video.OpenURL(u)
				select {
				case ready <- player:
				case <-stop:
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
	writable := editable && !r.o.Streaming
	if n.Type == "Code" {
		code, lang := n.s("code"), n.s("language")
		if editable {
			code = str(n.value())
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, cmp.Or(str(n.Accessibility["label"]), lang, "Code")).Grow(1).Bold()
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
	if n.s("mode") == "split" {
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
