package composer

import (
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
)

var rowTransition = ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseInOut}

// Options contains only frame-local presentation and input policy. Leave
// SubmitLabel empty to use the editor without a submit button.
type Options struct {
	DrawerDepth                                         float32
	Glass                                               ui.PlatformView
	FloatingGlass                                       bool
	Label, Placeholder, EmptyText, SubmitLabel          string
	Compact, AutoFocus, EnterSends, CanSubmit, ReadOnly bool
	HasAttachments, Inline, KeepExpanded                bool
	Quote, Preview                                      func()
	Content                                             func(height float32)
	LeadingAction, TrailingMeta, TrailingAction         func(size float32)
	OnPaste                                             func(ui.Services) bool
	History                                             func() []Draft // Newest first, fetched when browsing starts.
}

func chip(ref Reference, icon ui.ImageSource) *richtext.Attachment {
	name := ref.Trigger + ref.Label
	layout := ui.ShapeText(name, ui.Font{Size: 13}, 0)
	w, h := layout.Size()
	const (
		iconSize = float32(13)
		iconGap  = float32(5)
	)
	padLeft := float32(7)
	extra := float32(0)
	if icon != nil {
		padLeft = 5
		extra = iconSize + iconGap - 2
	}
	return &richtext.Attachment{
		Name: name, Data: ref, Width: w + 14 + extra, Height: h + 4,
		Draw: func(p *ui.Painter, r ui.Rect) {
			t := p.Theme()
			// Attachments stand on the baseline. Match the text's descent.
			r.Y += 3
			p.Fill(r, t.Accent.Alpha(0.12), 5)
			p.Clip(r, 5, func() {
				textX := r.X + padLeft
				if icon != nil {
					ir := ui.Rect{X: textX, Y: r.Y + (r.H-iconSize)/2, W: iconSize, H: iconSize}
					p.Clip(ir, 3, func() { p.Image(icon, ir, ui.Contain) })
					textX += iconSize + iconGap
				}
				p.TextLayout(layout, textX, r.Y+(r.H-h)/2, t.Accent)
			})
		},
	}
}

// Message shows the submitted draft without re-interpreting typed text as
// references. It remains selectable as a single paragraph.
func Message(ctx *ui.Context, d Draft) ui.Element {
	return MessageSelectable(ctx, d, true)
}

// MessageSelectable shows the submitted draft, optionally enabling text
// selection. On touch screens, omitting Selectable lets a long press reach the
// enclosing message bubble.
func MessageSelectable(ctx *ui.Context, d Draft, selectable bool) ui.Element {
	t := ctx.Theme()
	spans := make([]ui.Span, 0, len(d))
	for _, part := range d {
		if r := part.Ref; r != nil {
			spans = append(spans, ui.Span{Text: r.Trigger + r.Label, Color: t.Accent,
				Background: t.Accent.Alpha(.11), Radius: 5, PaddingX: 5, PaddingY: 2})
		} else {
			spans = append(spans, ui.Span{Text: part.Text})
		}
	}
	el := ui.RichText(ctx, spans...)
	if selectable {
		el.Selectable()
	}
	return el
}

func (c *Composer) key(k ui.Key, mods ui.Modifiers, o Options, svc ui.Services) bool {
	// A keyboard shortcut handled by the editor bypasses OnCommand.
	if mods == ui.Cmd {
		switch k {
		case ui.KeyC:
			return c.clipboard(svc, "copy", o)
		case ui.KeyX:
			return c.clipboard(svc, "cut", o)
		case ui.KeyV:
			return c.clipboard(svc, "paste", o)
		}
	}
	if o.ReadOnly || (k != ui.KeyEnter && k != ui.KeyTab && k != ui.KeyUp && k != ui.KeyDown && k != ui.KeyEscape) {
		return false
	}
	if mods == 0 {
		q, items, i := c.choices()
		if q.trigger != 0 {
			if k == ui.KeyEscape {
				c.dismissed = q
				return true
			}
			if len(items) == 0 {
				// Enter while a catalog is loading must not submit a partial token.
				return k == ui.KeyEnter
			}
			switch k {
			case ui.KeyUp:
				i = (i + len(items) - 1) % len(items)
			case ui.KeyDown:
				i = (i + 1) % len(items)
			case ui.KeyEnter, ui.KeyTab:
				c.pick(q, items[i])
				return true
			}
			c.selected = items[i].ID
			c.list.ScrollIntoView(i)
			return true
		}
		if o.History != nil && (k == ui.KeyUp || k == ui.KeyDown) {
			return c.browse(k, o.History)
		}
	}
	if k == ui.KeyEnter && (mods == ui.Cmd || (mods == 0 && o.EnterSends)) {
		c.submit = o.CanSubmit
		return true
	}
	return false
}

// MyGo's default plain-text clipboard representation omits attachments.
// Copy reference labels as literal text, never as permission to bind a new
// reference in another workspace.
func (c *Composer) clipboard(s ui.Services, name string, o Options) bool {
	if name == "paste" {
		return !o.ReadOnly && o.OnPaste != nil && o.OnPaste(s)
	}
	if name != "copy" && (name != "cut" || o.ReadOnly) {
		return false
	}
	a, z := c.doc.Selection()
	selection := c.doc.Text().Slice(min(a, z), max(a, z))
	if !strings.ContainsRune(selection.String(), richtext.ObjectReplacement) {
		return false
	}
	s.WriteClipboard(parts(selection).String())
	if name == "cut" {
		c.doc.InsertText("")
	}
	return true
}

// View reports a submission once. The caller owns delivery and clears the
// draft only when delivery succeeds.
func (c *Composer) View(ctx *ui.Context, o Options) bool {
	t := ctx.Theme()
	svc := ctx.Services()
	canSend := !o.ReadOnly && o.CanSubmit && (o.HasAttachments || strings.TrimSpace(c.doc.Text().String()) != "")
	ui.Column(ctx.Key(c)).FillWidth().Gap(t.Space(2)).Children(func() {
		if !o.ReadOnly && c.editor.Focused(ctx) {
			if q, items, i := c.choices(); q.trigger != 0 {
				c.picker(ctx, o, q, items, i)
			}
		}
		var box ui.Element
		if o.Glass != nil || o.FloatingGlass {
			// Sample the scrolling timeline directly in Metal. When a platform
			// lens view is provided, blend it below the clear glass shader.
			style := glass.Regular
			if o.Glass != nil {
				style = glass.Clear
			}
			box = ui.Column(ctx.Key("editor")).FillWidth().Radius(26).
				Material(glass.Glass{Style: style}).Opacity(1-.96*o.DrawerDepth).
				Border(.75, ui.Transparent).BorderLinearGradient(ui.LinearGradient{
				Angle: 155, From: ui.RGBA(255, 255, 255, .45), To: ui.RGBA(255, 255, 255, .08),
			})
		} else {
			box = ui.Column(ctx.Key("editor")).FillWidth().Background(t.Surface).Border(1, t.Border).Radius(t.Radius + t.Space(1)).
				Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
			if o.Inline {
				box.Radius(t.Space(6.5))
			}
			if box.FocusWithin() {
				box.BorderColor(t.Accent.Alpha(.7))
			}
		}
		box.Children(func() {
			if o.Glass != nil {
				ui.NativeView(ctx.Key("native-glass"), o.Glass).Absolute().Left(0).Top(0).Right(0).Bottom(0).
					ZIndex(-1).Radius(26).Opacity(.38).PassThrough()
			}
			body := ui.Column(ctx).FillWidth().Gap(t.Space(1.5)).Padding(t.Space(2.5), t.Space(2.5), t.Space(2))
			if o.Inline {
				body.Padding(t.Space(1))
			}
			body.Children(func() {
				if o.Quote != nil {
					ui.Box(ctx.Key("composer-quote")).FillWidth().Transition(motion.CollapseSlotTransition).Children(o.Quote)
				}
				if o.Preview != nil {
					o.Preview()
				}
				editorHeight := t.Rem(2.8)
				buttonSize := t.Space(9)
				if o.Compact {
					editorHeight = t.Rem(2.4)
					buttonSize = t.Space(11)
				}
				var expansion, lift float32
				if o.Inline {
					editorHeight = t.Rem(1.6)
					target := float32(0)
					if c.editor.Focused(ctx) || c.doc.Text().Len() > 0 || o.KeepExpanded {
						target = 1
					}
					expansion = body.AnimateTo("action-row", target, rowTransition)
					if h, ok := c.doc.ContentHeight(); ok && target > 0 {
						editorHeight = min(t.Rem(6.4), max(editorHeight, h))
					}
					lift = body.AnimateTo("editor-lift", target*(editorHeight+t.Space(3)), rowTransition)
					editorHeight = body.AnimateTo("line-height", editorHeight, rowTransition)
				}
				editor := func() {
					if o.Content != nil {
						o.Content(editorHeight)
					} else {
						edit := richtext.EditorBase(ctx, c.doc, richtext.EditorOptions{
							Label: o.Label, Placeholder: o.Placeholder, NoMarkdown: true, ReadOnly: o.ReadOnly,
							OnKey:     func(k ui.Key, mods ui.Modifiers) bool { return c.key(k, mods, o, svc) },
							OnCommand: func(name string) bool { return c.clipboard(svc, name, o) },
						}).Bind(&c.editor).FillWidth().Height(editorHeight).Padding(0, t.Space(1))
						if o.AutoFocus {
							edit.AutoFocus()
						}
					}

				}
				if !o.Inline {
					editor()
				}
				if o.Inline || o.LeadingAction != nil || o.TrailingMeta != nil || o.TrailingAction != nil || o.SubmitLabel != "" {
					row := ui.Row(ctx.Key("actions")).FillWidth().AlignItems(ui.Center).Gap(t.Space(1.5))
					if o.Inline {
						row.Gap(0).MinHeight(buttonSize)
						row.PaddingTop(lift)
					}
					row.Children(func() {
						if o.LeadingAction != nil {
							o.LeadingAction(buttonSize)
						}
						if o.Inline {
							// Keep the same parent and key through focus changes so the
							// platform input session, marked text and caret survive.
							field := ui.Box(ctx.Key("field")).MinWidth(0)
							if expansion == 0 {
								field.Grow(1)
							} else {
								// The spacer tracks the actual gap between actions, including
								// the optional usage, speech and send buttons. Widen the field
								// after it has started moving clear of those controls.
								gap := ui.Spacer(ctx.Key("action-gap")).LayoutBounds()
								if gap.W == 0 {
									gap = field.LayoutBounds()
								}
								r := row.LayoutBounds()
								inset := t.Space(2)
								remaining := min(1, (1-expansion)*1.7)
								remaining = remaining * remaining * (3 - 2*remaining)
								left := inset + remaining*(gap.X-r.X-inset)
								right := inset + remaining*(r.X+r.W-gap.X-gap.W-inset)
								top := inset + (1-expansion)*((buttonSize-editorHeight)/2-inset)
								field.Absolute().Top(top).Left(left).Right(right)
							}
							field.Children(editor)
						} else {
							ui.Spacer(ctx)
						}
						if o.TrailingMeta != nil {
							o.TrailingMeta(buttonSize)
						}
						if o.TrailingAction != nil {
							o.TrailingAction(buttonSize)
						}
						if o.SubmitLabel != "" && (canSend || !o.Inline && o.TrailingAction == nil) && sendButton(ctx, o.SubmitLabel, buttonSize, canSend) {
							c.submit = true
						}
					})
				}
			})
		})
	})
	submit := c.submit
	c.submit = false
	return submit && canSend
}

func sendButton(c *ui.Context, label string, size float32, enabled bool) bool {
	t := c.Theme()
	button := message.ActionFocus(ui.PrimaryButton(c.Key("send"), "").Label(label).Tooltip(label)).
		Size(size, size).Padding(0).Radius(size / 2).Center().Disabled(!enabled).
		Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
	targetColor := t.AccentText
	if t.Dark {
		targetColor = t.Background
	}
	if !enabled {
		button.Background(t.SurfaceHover)
		targetColor = t.TextMuted
	}
	color := button.AnimateColor("send-ink", targetColor, motion.ControlEase)
	button.Children(func() {
		icon := icons.Draw(c, "arrow-up", t.Space(5), color)
		if enabled {
			motion.PressScale(button, icon, 0.86)
		}
	})
	return button.Clicked()
}

func (c *Composer) picker(ctx *ui.Context, o Options, q query, items []Item, selected int) {
	t := ctx.Theme()
	ui.Column(ctx.Key("picker")).FillWidth().Background(t.Surface).Radius(t.Radius).
		Border(1, t.Border).Padding(t.Space(1)).Transition(motion.PickerTransition).Children(func() {
		if len(items) == 0 {
			msg := c.providers[q.trigger].Status
			if msg == "" {
				msg = o.EmptyText
			}
			ui.Text(ctx, msg).TextColor(t.TextMuted).Padding(t.Space(2)).SingleLine()
			return
		}
		_, h := ctx.Size()
		top, _, bottom, _ := ctx.SafeArea()
		rowHeight := t.Space(11)
		maxHeight := max(rowHeight, min(rowHeight*5, (h-top-bottom)*.32))
		hasIcons := false
		for _, it := range items {
			if it.Icon != nil {
				hasIcons = true
				break
			}
		}
		iconSize := t.Space(6)
		c.list.Key = func(i int) any { return items[i].ID }
		ui.List(ctx, &c.list, len(items), func(i int) {
			it := items[i]
			row := ui.ButtonBase(ctx).FillWidth().Height(rowHeight).KeepFocus().AccessSelected(i == selected).
				Label(strings.TrimSpace(it.Label+" "+it.Detail)).AlignItems(ui.Center).Justify(ui.Start).Gap(t.Space(2)).
				Padding(0, t.Space(2.5)).Radius(t.Radius - t.Space(1)).Background(ui.Transparent).
				Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
			if i == selected {
				row.Background(t.Accent.Alpha(.12))
			} else if row.Hovered() {
				row.Background(t.SurfaceHover)
			}
			row.Children(func() {
				if it.Icon != nil {
					icons.DrawLogoTile(ctx, it.Icon, iconSize, t.SurfaceHover, t.Text)
				} else if hasIcons {
					ui.Box(ctx).Size(iconSize, iconSize).Shrink(0).Radius(iconSize * .3).Center().Background(t.Accent.Alpha(.11)).Children(func() {
						ui.Text(ctx, string(q.trigger)).TextColor(t.Accent).Bold().FontSize(t.Rem(.85))
					})
				} else {
					ui.Text(ctx, string(q.trigger)).TextColor(t.Accent).Bold()
				}
				ui.Text(ctx, it.Label).MaxWidthPercent(68).SingleLine().Bold()
				if it.Detail != "" {
					ui.Text(ctx, it.Detail).Grow(1).MinWidth(0).SingleLine().TextColor(t.TextMuted).FontSize(t.Rem(.85))
				}
			})
			if row.Clicked() {
				c.pick(q, it)
			}
		}).Label(c.providers[q.trigger].Title).Height(min(float32(len(items))*rowHeight, maxHeight)).FillWidth()
	})
}
