package attachment

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
)

type Content struct {
	Picture Picture
	Video   *ui.VideoPlayer
	Text    string
}

func (c Content) Close() {
	c.Picture.Close()
	if c.Video != nil {
		c.Video.Close()
	}
}

type ViewerLabels struct {
	Title, Close, Copy, Copied, Save, Loading, Unavailable string
	Video                                                  VideoControlsLabels
}

// Viewer hosts the full content of an attachment while the preview dialog is open.
type Viewer struct {
	open, loading, failed, copied bool
	label                         string
	content                       Content
	rows                          []string
	list                          ui.ListState
	save                          func()
	cancel                        context.CancelFunc
}

func (v *Viewer) Show(parent context.Context, item Preview, dispatch func(func())) {
	v.Close()
	ctx, cancel := context.WithCancel(parent)
	v.open, v.loading, v.label, v.save, v.cancel = true, true, item.Label, item.Save, cancel
	go func() {
		content, err := item.Load(ctx)
		rows := textRows(content.Text)
		dispatch(func() {
			if ctx.Err() != nil {
				content.Close()
				return
			}
			v.loading = false
			v.failed = err != nil
			v.content, v.rows = content, rows
		})
	}()
}

// Open reports whether the attachment preview dialog is currently shown.
func (v *Viewer) Open() bool {
	return v != nil && v.open
}

func (v *Viewer) Close() {
	if v.cancel != nil {
		v.cancel()
	}
	v.content.Close()
	*v = Viewer{}
}

func (v *Viewer) View(c *ui.Context, labels ViewerLabels) {
	if !v.open {
		return
	}
	t := c.Theme()
	w, h := c.Size()
	top, right, bottom, left := c.SafeArea()
	margin := t.Space(4)
	width := min(w-left-right-2*margin, t.Rem(64))
	height := min(h-top-bottom-2*margin, t.Rem(50))
	if v.content.Picture.Valid() {
		if iw, ih := v.content.Picture.Size(); iw > 0 && ih > 0 {
			inset := 2 * (t.Space(3) + 1)
			header := message.ActionSize(c) + t.Space(2)
			scale := min((width-inset)/float32(iw), (height-inset-header)/float32(ih))
			width = min(width, max(t.Rem(12), float32(iw)*scale+inset))
			height = float32(ih)*scale + inset + header
		}
	} else if v.content.Video != nil {
		if vw, vh := v.content.Video.Size(); vw > 0 && vh > 0 {
			inset := 2 * (t.Space(3) + 1)
			chrome := message.ActionSize(c) + t.Space(8) + 2*t.Space(2)
			scale := min((width-inset)/float32(vw), (height-inset-chrome)/float32(vh))
			width = min(width, max(t.Rem(24), float32(vw)*scale+inset))
			height = min(height, max(t.Rem(16), float32(vh)*scale+inset+chrome))
		}
	}
	ui.DialogBase(c, &v.open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, .6)).Padding(top, right, bottom, left)
		panel.Label(labels.Title).Width(width).Height(height).Radius(t.Radius).
			Background(t.Background).Border(1, t.Border).Padding(t.Space(3)).Gap(t.Space(2)).
			Transition(motion.DialogPanelTransition)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
			ui.Text(c, v.label).Bold().Grow(1).MinWidth(0).SingleLine().Ellipsis("…").Tooltip(v.label)
			if v.content.Text != "" {
				copyLabel := labels.Copy
				if v.copied {
					copyLabel = labels.Copied
				}
				if ui.Button(c.Key("copy"), copyLabel).Clicked() {
					c.WriteClipboard(v.content.Text)
					v.copied = true
				}
			}
			if v.save != nil && labels.Save != "" {
				if message.Action(c.Key("save"), "download", labels.Save, false) {
					v.save()
				}
			}
			if message.ActionButton(c.Key("close"), "x", labels.Close, message.ActionOptions{}).AutoFocus().Clicked() {
				v.open = false
			}
		})
		switch {
		case v.loading:
			ui.Text(c, labels.Loading).TextColor(t.TextMuted).Center().Grow(1).FillWidth()
		case v.failed:
			ui.Text(c, labels.Unavailable).TextColor(t.Danger).Center().Grow(1).FillWidth()
		case v.content.Picture.Valid():
			v.content.Picture.Element(c).Label(v.label).Fit(ui.Contain).Grow(1).MinHeight(0).FillWidth()
		case v.content.Video != nil:
			if v.content.Video.Err() != nil {
				msg := labels.Video.Unavailable
				if msg == "" {
					msg = labels.Unavailable
				}
				ui.Text(c, msg).TextColor(t.Danger).Center().Grow(1).FillWidth()
			} else {
				videoViewerBody(c, v.label, v.content.Video, labels.Video)
			}
		default:
			ui.List(c, &v.list, len(v.rows), func(i int) {
				ui.Text(c, v.rows[i]).FillWidth().Selectable()
			}).Grow(1).MinHeight(0).FillWidth().Background(t.Surface).Padding(t.Space(3)).Radius(t.Radius)
		}
	})
	if !v.open {
		v.Close()
	}
}

// Keep layout bounded even for log files or a paste with one very long line.
// The original text remains available for copying, including its line endings.
func textRows(text string) []string {
	const rowBytes = 2048
	var rows []string
	for text != "" {
		end := min(len(text), rowBytes)
		if end < len(text) {
			if line := strings.LastIndexByte(text[:end], '\n'); line >= 0 {
				end = line + 1
			} else {
				for end > 0 && !utf8.RuneStart(text[end]) {
					end--
				}
				if end == 0 {
					end = rowBytes
				}
			}
		}
		rows = append(rows, strings.TrimSuffix(text[:end], "\n"))
		text = text[end:]
	}
	return rows
}
