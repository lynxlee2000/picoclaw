package chat

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/textutil"
)

func (p *Pane) quote(c *ui.Context, text string) {
	if p.input.sending || strings.TrimSpace(text) == "" {
		return
	}
	p.input.quote = text
	p.input.Focus(c)
}

// The preview is short and inert. The draft retains the exact Markdown.
func quoteExcerpt(text string) string {
	doc := parser.Parse(textutil.TruncateRunes(text, 512))
	var b strings.Builder
	for i := 1; i < doc.Len(); i++ {
		if doc.Block(i).Kind == parser.CodeBlock {
			b.WriteString(doc.Lines(i))
			b.WriteByte(' ')
			continue
		}
		parts := doc.Inlines(i)
		for _, part := range parts {
			if part.Kind == parser.LineBreak || part.Kind == parser.SoftBreak {
				b.WriteByte(' ')
			} else {
				b.WriteString(part.Text)
			}
		}
		if len(parts) > 0 {
			b.WriteByte(' ')
		}
	}
	if excerpt := strings.Join(strings.Fields(b.String()), " "); excerpt != "" {
		return excerpt
	}
	return textutil.TruncateRunes(text, 512)
}

// Render the same quote inside a sent bubble and above the draft editor.
func quoteView(c *ui.Context, text string, input *draft, selectable bool, l locales.Messages) {
	t := c.Theme()
	box := ui.Row(c).Gap(t.Space(2)).AlignItems(ui.Center).BorderStartWidth(t.Space(.65)).
		BorderColor(t.Accent).PaddingStart(t.Space(2.5))
	if input != nil {
		box.PaddingY(t.Space(.75)).MarginStart(t.Space(3)).MarginEnd(t.Space(1)).MarginTop(t.Space(1.5))
	}
	type preview struct{ raw, display string }
	value := ui.Local(box, struct{}{}, func() preview { return preview{} })
	if value.raw != text {
		value.raw, value.display = text, quoteExcerpt(text)
	}
	box.Children(func() {
		icons.Draw(c, "quote", t.Rem(.98), t.TextMuted)
		excerpt := ui.Text(c, value.display).TextColor(t.TextMuted).FontSize(t.Rem(.88)).MinWidth(0).Shrink(1).MaxLines(2)
		if input != nil {
			excerpt.Grow(1)
			if message.Action(c, "x", l.MessageRemoveQuote(), input.sending) {
				input.quote = ""
				c.Invalidate()
			}
		} else if selectable {
			excerpt.Selectable()
		}
	})
}

func selectedText(parts []ui.SelectedText) string {
	var lines []string
	for _, part := range parts {
		runes := []rune(part.Text)
		if part.Start >= 0 && part.Start < part.End && part.End <= len(runes) {
			lines = append(lines, string(runes[part.Start:part.End]))
		}
	}
	return strings.Join(lines, "\n\n")
}

type (
	selectionKey     struct{}
	selectionMenuKey struct {
		body uint64
		gen  uint64
	}
)

// Keep the menu by the end of the selection, even while the pointer moves
// from the paragraph to the buttons. It never participates in list layout.
func (p *Pane) selectionActions(c *ui.Context, body ui.Element) {
	type selection struct {
		x, y      float32
		value     string
		gen       uint64
		dismissed bool
	}
	state := ui.Local(body, selectionKey{}, func() selection { return selection{} })
	if body.Selecting() {
		state.x, state.y, _ = body.PointerPosition()
		state.value, state.dismissed = "", false
		return
	}
	text := selectedText(body.SelectedTexts())
	if text == "" {
		state.value, state.dismissed = "", false
		return
	}
	if body.FocusLeft() || !body.FocusWithin() {
		state.value, state.dismissed = text, true
		return
	}
	if text != state.value {
		if state.value != "" || state.x == 0 && state.y == 0 {
			state.x, state.y, _ = body.PointerPosition()
		}
		state.value, state.dismissed = text, false
		state.gen++
	}
	if state.dismissed {
		return
	}
	t := c.Theme()
	box := body.Bounds()
	w, h := c.Size()
	top, right, bottom, left := c.SafeArea()
	padding := t.Space(1)
	rowHeight := t.Rem(2.2)
	if p.phone || w < t.Rem(32) {
		rowHeight = t.Rem(2.8)
	}
	width := min(t.Rem(7.8), w-left-right-t.Space(4))
	height := 2 * (rowHeight + padding + 1)
	x := max(left+t.Space(2), min(box.X+state.x-width/2, w-right-width-t.Space(2)))
	y := box.Y + state.y - height - t.Space(3)
	if y < top+t.Space(1) {
		y = box.Y + state.y + t.Space(5)
	}
	if y < top || y+height > h-bottom {
		return
	}
	ui.Overlay(c, func() {
		menu := ui.Column(c).Key(selectionMenuKey{body: body.ID(), gen: state.gen}).Absolute().Top(y).Left(x).Width(width).Height(height).Padding(padding).KeepFocus().
			Background(t.Surface).Border(1, t.Border).Radius(t.Radius).Shadow(0, t.Space(1), t.Space(4), 0, ui.RGBA(0, 0, 0, .14)).
			Transition(motion.PopoverTransition)
		if menu.OverlayShortcut(0, ui.KeyEscape) || menu.PressedOutside() {
			state.dismissed = true
			c.Invalidate()
			return
		}
		menu.Children(func() {
			if message.SelectionActions(c, text, rowHeight, p.input.sending) {
				state.dismissed = true
				p.quote(c, text)
			}
		})
	})
}
