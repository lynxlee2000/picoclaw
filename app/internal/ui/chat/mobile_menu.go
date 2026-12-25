package chat

import (
	"math"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
	"github.com/sipeed/picoclaw/app/internal/iosnav"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type mobileMessageTarget struct {
	user        bool
	text        string
	quote       string
	usage       *store.UsageMeta
	attachments []protocol.Attachment
	surfaceID   string
}

func (t mobileMessageTarget) hasAny() bool {
	return t.text != "" || t.quote != "" || len(t.attachments) > 0 || t.surfaceID != "" || hasUsageMeta(t.usage)
}

type mobileMessageMenu struct {
	// Native iOS lifted real-message overlay + Liquid Glass menu state.
	overlayOpen  bool
	selecting    bool
	overlayRow   timelineRow
	overlayKey   any
	target       mobileMessageTarget
	origin       ui.Rect
	cardHandle   ui.Handle
	cardFrame    ui.Rect
	menuShown    bool
	lastMenuX    float32
	lastMenuY    float32
	items        []iosnav.MessageMenuItem

	// Turn usage bottom sheet and deferred UI actions.
	statsOpen     bool
	statsSheet    motion.SheetTransition
	statsUsage    *store.UsageMeta
	pendingCopy   string
	focusComposer bool
}

// OverlayDepth reports whether any mobile message overlay, sheet, or modal is
// covering the chat chrome (iOS tab bar and floating composer glass).
func (p *Pane) OverlayDepth() float32 {
	if p == nil {
		return 0
	}
	if p.ui.mobileMenu.overlayOpen || p.ui.mobileMenu.statsOpen ||
		p.modelState.picker.Open ||
		p.approvalSlotsState.Open() || p.slots.Open() ||
		p.viewer.Open() || p.pairing {
		return 1
	}
	return 0
}

func (p *Pane) dismissMobileOverlay() {
	if p == nil {
		return
	}
	p.overlayGen++
	menu := &p.ui.mobileMenu
	if menu.menuShown {
		iosnav.DismissFloatingMenu()
		menu.menuShown = false
	}
	if menu.selecting {
		iosnav.DismissSelectOverlay()
		menu.selecting = false
	}
	menu.overlayOpen = false
	menu.items = nil
}

func attachmentQuoteText(m store.ChatMessage, files []protocol.Attachment, l locales.Messages) string {
	if len(files) == 0 {
		return ""
	}
	parts := make([]string, 0, len(files))
	for i, file := range files {
		kind := l.ChatFileAttachment()
		switch {
		case file.Type == "image":
			kind = l.ChatImageAttachment()
		case file.Type == "audio" || file.Type == "voice":
			kind = l.ChatVoiceMessage()
		case isVideoAttachment(file):
			kind = l.ChatVideoAttachment()
		}
		name := strings.TrimSpace(file.Filename)
		if i == 0 && m.ArtifactCard != nil {
			name = firstNonEmpty(m.ArtifactCard.Title, name)
			if path := strings.TrimSpace(m.ArtifactCard.FilePath); path != "" && path != name {
				if name != "" {
					name += " (" + path + ")"
				} else {
					name = path
				}
			}
		}
		if name != "" {
			parts = append(parts, "["+kind+"] "+name)
		} else {
			parts = append(parts, "["+kind+"]")
		}
	}
	return strings.Join(parts, ", ")
}

func (p *Pane) mobileMessageTarget(row timelineRow, l locales.Messages) mobileMessageTarget {
	m := row.message
	if m == nil {
		return mobileMessageTarget{}
	}
	t := mobileMessageTarget{
		user:        m.Kind == "user",
		attachments: messageAttachments(*m),
	}
	if m.Surface != nil {
		t.surfaceID = m.Surface.SurfaceID
	}
	if m.Kind == "user" {
		if sent, ok := p.ui.sent[m.ID]; ok {
			t.text = sent.text.String()
		} else {
			_, t.text = protocol.SplitQuote(m.Text)
		}
		if t.text != "" {
			t.quote = t.text
		} else {
			t.quote = attachmentQuoteText(*m, t.attachments, l)
		}
		return t
	}
	if row.footer != nil {
		t.text = row.footer.text
		if t.text == "" && m.Surface == nil && strings.TrimSpace(m.Text) != "" {
			t.text = m.Text
		}
		t.usage = row.footer.usage
	} else if isReply(m) && m.Done && m.Surface == nil && strings.TrimSpace(m.Text) != "" {
		t.text = m.Text
	}
	switch {
	case t.text != "":
		t.quote = t.text
	case len(t.attachments) > 0:
		t.quote = attachmentQuoteText(*m, t.attachments, l)
	case strings.TrimSpace(m.Text) != "":
		t.quote = strings.TrimSpace(m.Text)
	}
	return t
}

func (p *Pane) buildNativeMenuItems(target mobileMessageTarget, l locales.Messages) []iosnav.MessageMenuItem {
	var items []iosnav.MessageMenuItem
	if target.quote != "" {
		items = append(items, iosnav.MessageMenuItem{
			ID:       "quote",
			Label:    l.MessageQuoteSelection(),
			Symbol:   "arrowshape.turn.up.left",
			Disabled: p.input.sending,
		})
	}
	if target.text != "" {
		items = append(items,
			iosnav.MessageMenuItem{
				ID:     "copy",
				Label:  l.MessageCopySelection(),
				Symbol: "doc.on.doc",
			},
			iosnav.MessageMenuItem{
				ID:     "select",
				Label:  l.MessageSelectText(),
				Symbol: "selection.pin.in.out",
			},
		)
	}
	if target.surfaceID != "" {
		items = append(items, iosnav.MessageMenuItem{
			ID:     "stage",
			Label:  l.StageOpen(),
			Symbol: "arrow.up.left.and.arrow.down.right",
		})
	}
	if len(target.attachments) > 0 {
		file := target.attachments[0]
		if file.Type == "audio" || file.Type == "voice" {
			state := p.media.audioState(file.URL)
			label, symbol := l.ChatAudioPlay(), "play.fill"
			if state.playing {
				label, symbol = l.ChatAudioPause(), "pause.fill"
			}
			items = append(items, iosnav.MessageMenuItem{
				ID:     "play",
				Label:  label,
				Symbol: symbol,
			})
		} else {
			items = append(items, iosnav.MessageMenuItem{
				ID:     "preview",
				Label:  l.ChatPreviewOpen(),
				Symbol: "eye",
			})
		}
		if p.SaveFile != nil && file.URL != "" {
			items = append(items, iosnav.MessageMenuItem{
				ID:     "save",
				Label:  l.ChatSaveFile(),
				Symbol: "square.and.arrow.down",
			})
		}
	}
	if target.text != "" || (len(target.attachments) > 0 && target.attachments[0].URL != "") {
		items = append(items, iosnav.MessageMenuItem{
			ID:     "share",
			Label:  l.MessageShare(),
			Symbol: "square.and.arrow.up",
		})
	}
	if hasUsageMeta(target.usage) {
		items = append(items, iosnav.MessageMenuItem{
			ID:     "stats",
			Label:  l.MessageTurnStats(),
			Symbol: "chart.bar",
		})
	}
	return items
}

func (p *Pane) openMobileOverlay(c *ui.Context, row timelineRow, key any, bounds ui.Rect, target mobileMessageTarget, l locales.Messages) {
	items := p.buildNativeMenuItems(target, l)
	if len(items) == 0 {
		return
	}
	p.dismissMobileOverlay()
	menu := &p.ui.mobileMenu
	menu.overlayOpen = true
	menu.selecting = false
	menu.overlayRow = row
	menu.overlayKey = key
	menu.target = target
	menu.origin = bounds
	menu.cardFrame = ui.Rect{}
	menu.menuShown = false
	menu.items = items
	c.Invalidate()
}

func (p *Pane) openMobileSelect(c *ui.Context, bounds ui.Rect, target mobileMessageTarget, l locales.Messages) {
	if target.text == "" {
		return
	}
	p.dismissMobileOverlay()
	menu := &p.ui.mobileMenu
	menu.overlayOpen = true
	menu.selecting = true
	menu.target = target
	menu.origin = bounds
	svc := c.Services()
	w, _ := c.Size()
	cardW := min(max(bounds.W, 120), w-32)
	cardX := float32(16)
	if target.user {
		cardX = max(16, w-16-cardW)
	}
	p.presentNativeSelect(svc, target, ui.Rect{X: cardX, Y: bounds.Y, W: cardW, H: bounds.H}, l)
	c.Invalidate()
}

func (p *Pane) presentNativeSelect(svc ui.Services, target mobileMessageTarget, frame ui.Rect, l locales.Messages) {
	conv := p.current
	gen := p.overlayGen
	iosnav.ShowSelectOverlay(
		target.text,
		target.user,
		frame.X, frame.Y, frame.W, frame.H,
		l.MessageQuoteSelection(),
		func(selected string) {
			p.dispatch(func() {
				if p.ctx.Err() != nil || p.current != conv || p.overlayGen != gen {
					return
				}
				p.ui.mobileMenu.selecting = false
				p.ui.mobileMenu.overlayOpen = false
				if !p.input.sending && strings.TrimSpace(selected) != "" {
					p.input.quote = selected
					p.ui.mobileMenu.focusComposer = true
				}
				svc.Invalidate()
			})
		},
		func() {
			p.dispatch(func() {
				if p.ctx.Err() != nil || p.current != conv || p.overlayGen != gen {
					return
				}
				p.ui.mobileMenu.selecting = false
				p.ui.mobileMenu.overlayOpen = false
				svc.Invalidate()
			})
		},
	)
}

func (p *Pane) handleMobileMenuAction(svc ui.Services, actionID string, target mobileMessageTarget, cardFrame ui.Rect, l locales.Messages) {
	menu := &p.ui.mobileMenu
	menu.menuShown = false
	if actionID == "select" && target.text != "" {
		menu.selecting = true
		p.presentNativeSelect(svc, target, cardFrame, l)
		svc.Invalidate()
		return
	}
	menu.overlayOpen = false
	menu.items = nil
	switch actionID {
	case "quote":
		if !p.input.sending && strings.TrimSpace(target.quote) != "" {
			p.input.quote = target.quote
			menu.focusComposer = true
		}
	case "copy":
		menu.pendingCopy = target.text
	case "stage":
		if target.surfaceID != "" {
			p.store.OpenStage(target.surfaceID)
		}
	case "preview":
		if len(target.attachments) > 0 {
			p.openAttachment(p.previewForAttachment(target.attachments[0], l))
		}
	case "play":
		if len(target.attachments) > 0 {
			p.media.toggleAudio(p, target.attachments[0].URL)
		}
	case "save":
		if len(target.attachments) > 0 {
			p.media.save(p, target.attachments[0], l)
		}
	case "share":
		if len(target.attachments) > 0 && target.attachments[0].URL != "" {
			p.media.share(p, target.attachments[0], target.text, l)
		} else if target.text != "" {
			text := target.text
			go func() {
				_ = mygo.Share(mygo.ShareOptions{Text: text})
			}()
		}
	case "stats":
		if hasUsageMeta(target.usage) {
			menu.statsUsage = target.usage
			menu.statsOpen = true
		}
	}
	svc.Invalidate()
}

// buildMobileMessageMenu populates the platform context menu on non-iOS touch
// targets (Android and headless tests).
func (p *Pane) buildMobileMessageMenu(c *ui.Context, m *ui.Menu, target mobileMessageTarget, l locales.Messages) {
	copyLabel, quoteLabel := l.MessageCopy(), l.MessageQuote()
	if target.user {
		copyLabel, quoteLabel = l.MessageCopyUser(), l.MessageQuoteUser()
	}
	if target.text != "" {
		if m.Item(copyLabel).Chosen() {
			svc := c.Services()
			text := target.text
			c.WriteClipboardThen(text, func(err error) {
				if err != nil {
					p.notify(l.MessageCopyFailed())
				} else {
					p.notify(l.MessageCopied())
				}
				svc.Invalidate()
			})
		}
	}
	if target.quote != "" && m.Item(quoteLabel).Disabled(p.input.sending).Chosen() {
		p.quote(c, target.quote)
	}
	if target.surfaceID != "" && m.Item(l.StageOpen()).Chosen() {
		p.store.OpenStage(target.surfaceID)
	}
	if len(target.attachments) > 0 {
		file := target.attachments[0]
		if file.Type == "audio" || file.Type == "voice" {
			state := p.media.audioState(file.URL)
			label := l.ChatAudioPlay()
			if state.playing {
				label = l.ChatAudioPause()
			}
			if m.Item(label).Chosen() {
				p.media.toggleAudio(p, file.URL)
			}
		} else if m.Item(l.ChatPreviewOpen()).Chosen() {
			p.openAttachment(p.previewForAttachment(file, l))
		}
		if p.SaveFile != nil && file.URL != "" && m.Item(l.ChatSaveFile()).Chosen() {
			p.media.save(p, file, l)
		}
	}
	if hasUsageMeta(target.usage) {
		if m.Item(l.MessageTurnStats()).Chosen() {
			p.ui.mobileMenu.statsUsage = target.usage
			p.ui.mobileMenu.statsOpen = true
		}
	}
}

func (p *Pane) renderMobileOverlay(c *ui.Context, l locales.Messages) {
	menu := &p.ui.mobileMenu
	if !menu.overlayOpen {
		return
	}
	t := c.Theme()
	w, h := c.Size()
	top, _, bottom, _ := c.SafeArea()
	sideMargin := float32(16)
	topLimit := top + 12
	bottomLimit := h - bottom - 16
	if bottomLimit <= topLimit+80 {
		bottomLimit = h - 16
	}

	scrim := ui.RGBA(0, 0, 0, 0.08)
	cardBg := t.Surface
	shadow := ui.RGBA(0, 0, 0, 0.14)
	if t.Dark {
		scrim = ui.RGBA(0, 0, 0, 0.28)
		shadow = ui.RGBA(0, 0, 0, 0.42)
	}
	if menu.target.user {
		cardBg = t.SurfaceHover
	}

	ui.Overlay(c, func() {
		back := ui.Box(c.Key("mobile-msg-overlay")).Absolute().Top(0).Bottom(0).Left(0).Right(0).Modal().
			Material(glass.Blur{Radius: 14}).Background(scrim)
		if back.Clicked() || back.OverlayShortcut(0, ui.KeyEscape) {
			p.dismissMobileOverlay()
			c.Invalidate()
			return
		}
		if menu.selecting || menu.overlayRow.message == nil {
			return
		}

		menuW := min(float32(188), w-sideMargin*2)
		menuH := float32(len(menu.items))*42 + 12
		gap := float32(10)
		maxPreviewH := max(float32(72), bottomLimit-topLimit-menuH-gap)

		cardW := w - sideMargin*2
		cardX := sideMargin
		if menu.target.user {
			cardW = min(max(menu.origin.W, 44), w*0.80, w-sideMargin*2)
			cardX = max(sideMargin, w-sideMargin-cardW)
		}

		estH := menu.origin.H
		if !menu.target.user {
			estH += 24
		}
		if estH < 48 {
			estH = 64
		}
		if measured := menu.cardHandle.Bounds(c).H; measured > 0 {
			estH = measured
		}
		cardH := min(estH, maxPreviewH)
		cardY := max(topLimit, min(menu.origin.Y, bottomLimit-menuH-gap-cardH))

		menuX := max(sideMargin, min(w-sideMargin-menuW, cardX))
		if menu.target.user {
			menuX = min(w-sideMargin-menuW, max(sideMargin, cardX+cardW-menuW))
		}
		menuY := min(bottomLimit-menuH, cardY+cardH+gap)
		if menuY < topLimit {
			menuY = topLimit
		}
		menu.cardFrame = ui.Rect{X: cardX, Y: cardY, W: cardW, H: cardH}
		svc := c.Services()

		back.Children(func() {
			card := ui.Box(c.Key("mobile-msg-preview")).Bind(&menu.cardHandle).Absolute().
				Left(cardX).Top(cardY).Width(cardW).MaxHeight(maxPreviewH).
				Background(cardBg).Radius(18).Border(0.5, t.Border).
				Shadow(0, 8, 22, 0, shadow).Draw(func(_ *ui.Painter, r ui.Rect) {
				if math.Abs(float64(r.H-cardH)) > 1 {
					svc.Invalidate()
				}
			})
			// Stop taps inside the preview from dismissing the backdrop while
			// still allowing vertical scrolling on tall messages.
			card.Clicked()
			card.Children(func() {
				clip := ui.Box(c.Key("mobile-msg-preview-clip")).FillWidth().MaxHeight(maxPreviewH).Radius(18).Clip()
				clip.Children(func() {
					scroll := ui.Scroll(c.Key("mobile-msg-preview-scroll")).FillWidth().MaxHeight(maxPreviewH)
					scroll.Children(func() {
						padY, padX := float32(12), float32(14)
						if menu.target.user {
							padY, padX = t.Space(2), t.Space(3)
						}
						content := ui.Column(c).FillWidth().Padding(padY, padX).Gap(t.Space(2)).IgnoreInput(true)
						if menu.target.user {
							content.LineHeight(1.5)
						}
						content.Children(func() {
							slots := p.messageParts(*menu.overlayRow.message, menu.overlayKey, false, l)
							if slots.Quote != nil {
								slots.Quote(c)
							}
							if slots.Body != nil {
								slots.Body(c)
							}
							if slots.Attachments != nil {
								slots.Attachments(c)
							}
						})
					})
				})
			})
		})

		if !menu.menuShown {
			menu.menuShown = true
			menu.lastMenuX, menu.lastMenuY = menuX, menuY
			target := menu.target
			conv := p.current
			gen := p.overlayGen
			iosnav.ShowFloatingMenu(menuX, menuY, menuW, menuH, menu.items, func(actionID string) {
				p.dispatch(func() {
					if p.ctx.Err() != nil || p.current != conv || p.overlayGen != gen {
						return
					}
					p.handleMobileMenuAction(svc, actionID, target, p.ui.mobileMenu.cardFrame, l)
				})
			})
		} else if math.Abs(float64(menuX-menu.lastMenuX)) > 1 || math.Abs(float64(menuY-menu.lastMenuY)) > 1 {
			menu.lastMenuX, menu.lastMenuY = menuX, menuY
			iosnav.PositionFloatingMenu(menuX, menuY)
		}
	})
}

func (p *Pane) mobileMessageSheet(c *ui.Context, l locales.Messages) {
	menu := &p.ui.mobileMenu
	if menu.pendingCopy != "" {
		text := menu.pendingCopy
		menu.pendingCopy = ""
		svc := c.Services()
		c.WriteClipboardThen(text, func(err error) {
			if err != nil {
				p.notify(l.MessageCopyFailed())
			} else {
				p.notify(l.MessageCopied())
			}
			svc.Invalidate()
		})
	}
	if menu.focusComposer {
		menu.focusComposer = false
		p.input.Focus(c)
	}
	p.renderMobileOverlay(c, l)
	if !hasUsageMeta(menu.statsUsage) {
		return
	}
	menu.statsSheet.Kick(c, menu.statsOpen)
	t := c.Theme()
	items := turnMetricItems(t, menu.statsUsage, l)
	_, winH := c.Size()
	top, _, bottom, _ := c.SafeArea()
	need := bottom + t.Space(12) + float32(len(items))*t.Rem(2.1)
	detent := min(0.85, max(0.28, need/max(winH-top, 1)))
	mobile.Sheet(c, &menu.statsOpen, mobile.SheetOptions{
		Detents:    []float32{detent},
		Background: &t.Surface,
		Label:      l.MessageTurnStats(),
	}, func() {
		ui.Column(c.Key("mobile-turn-stats")).FillWidth().Padding(t.Space(2), t.Space(4), t.Space(4)).Gap(t.Space(2)).Children(func() {
			ui.Text(c, l.MessageTurnStats()).FontSize(t.Rem(1.05)).Bold().TextColor(t.Text)
			ui.Divider(c)
			message.MetricRows(c, items)
		})
	})
}
