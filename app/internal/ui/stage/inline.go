package stage

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	native "github.com/sipeed/picoclaw/app/internal/ui/genui"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/genui"
)

// revisionNeighbors returns the previous and next revision numbers around current
// for undo/redo navigation (0 means unavailable).
func revisionNeighbors(history []genui.CanvasRevision, latest, current uint64) (prev, next uint64) {
	if len(history) == 0 {
		return 0, 0
	}
	revs := make([]uint64, 0, len(history)+1)
	for _, v := range history {
		revs = append(revs, v.Revision)
	}
	revs = append(revs, latest)
	for idx, r := range revs {
		if r == current {
			if idx > 0 {
				prev = revs[idx-1]
			}
			if idx+1 < len(revs) {
				next = revs[idx+1]
			}
			return prev, next
		}
	}
	return 0, 0
}

// RenderInline selects a native SVG, frozen preview, or live sandbox for this revision.
func (h *Controller) RenderInline(c *ui.Context, item genui.Item, streaming bool, onExpand func()) {
	if item.Canvas == nil {
		return
	}
	t, l := c.Theme(), locales.In(c.Locale())
	if h.notice != "" {
		c.Toast(h.notice)
		h.notice = ""
	}
	// Persist slot state (frozen, height, selectedRev, sourceMode, snapshot) on the
	// controller keyed by InstanceID so ui.List row recycling does not destroy frozen
	// markers and thrash OS WebViews on scroll.
	radius := max(float32(14), t.Radius*1.4)
	frame := ui.Column(c).FillWidth().MinWidth(0).Radius(radius).Clip()
	slot := h.slots[item.InstanceID]
	if slot == nil {
		if live := h.inline[item.InstanceID]; live != nil {
			slot = live
		} else {
			slot = &inlineSlot{key: item.InstanceID, height: defaultInlineH}
		}
		if h.slots == nil {
			h.slots = make(map[string]*inlineSlot)
		}
		h.slots[item.InstanceID] = slot
	}
	latest := item.Revision
	if !streaming && slot.selectedRev != 0 {
		found := false
		for _, v := range item.History {
			if v.Revision == slot.selectedRev {
				item.Revision = v.Revision
				canvasCopy := v.Canvas
				item.Canvas = &canvasCopy
				found = true
				break
			}
		}
		if !found {
			slot.selectedRev = 0
		}
	}
	if !slot.sourceMode {
		h.prepareSlot(slot, item, streaming, t)
	}
	height := inlineHeight(item.Canvas, slot.height)
	prevRev, nextRev := revisionNeighbors(item.History, latest, item.Revision)

	floating := !streaming && (slot.svg != nil || item.Canvas.Chrome == genui.ChromeFrameless || item.Canvas.Placement == genui.PlacementInline && item.Canvas.Chrome != genui.ChromeToolbar)

	if !floating {
		frame.Background(t.Surface).Border(1, t.Border)
	}
	frame.Children(func() {
		toolbar := func() {
			row := ui.Row(c).Gap(4).AlignItems(ui.Center)
			if floating {
				if !mobile && !frame.Hovered() && !slot.tools && !slot.sourceMode && !slot.frozen {
					row.Absolute().Top(6).Right(6).ZIndex(2).Children(func() {
						if canvasIconBtn(c, "menu", l.StageOpen(), false, false).Clicked() {
							slot.tools = true
						}
					})
					return
				}
				if frame.Hovered() {
					slot.tools = false
				}
				row.Absolute().Top(6).Right(6).ZIndex(2).Padding(3).Radius(14).Background(t.Surface.Alpha(.92)).Border(1, t.Border)
			} else {
				row.FillWidth().Height(44).Padding(0, 10, 0, 16).Background(t.Surface)
			}
			row.Children(func() {
				if !floating {
					title := item.Title
					if title == "" {
						title = "Canvas"
					}
					ui.Text(c, title).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(t.Rem(.88)).FontWeight(550).TextColor(t.Text)
				}
				if streaming {
					ui.Row(c).Gap(6).AlignItems(ui.Center).PaddingRight(4).Children(func() {
						ui.Spinner(c)
						ui.Text(c, l.StageBuilding()).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
					})
					return
				}
				if len(item.History) > 0 {
					if canvasIconBtn(c, "undo", fmt.Sprintf("v%d", prevRev), false, prevRev == 0).Clicked() && prevRev != 0 {
						slot.selectedRev = prevRev
					}
					if canvasIconBtn(c, "redo", fmt.Sprintf("v%d", nextRev), false, nextRev == 0).Clicked() && nextRev != 0 {
						if nextRev == latest {
							slot.selectedRev = 0
						} else {
							slot.selectedRev = nextRev
						}
					}
				}
				srcIcon, srcLabel := "code", l.StageSource()
				if slot.sourceMode {
					srcIcon, srcLabel = "eye", l.StagePreview()
				}
				if canvasIconBtn(c, srcIcon, srcLabel, slot.sourceMode, false).Clicked() {
					slot.sourceMode = !slot.sourceMode
				}
				if !floating && slot.view != nil && !slot.sourceMode {
					if canvasIconBtn(c, "refresh", l.StageReload(), false, false).Clicked() {
						d, ok := h.Protocol.docFor(slot.view.Page())
						if ok {
							d.token = ""
							h.replaceInline(d)
						}
						slot.view.Page().Reload()
					}
				}
				if h.win != nil {
					canvasExportPill(c, l.StageExport(), func(m *ui.Menu) {
						ext := map[genui.CanvasKind]string{"html": "html", "svg": "svg", "mermaid": "mmd"}[item.Canvas.Kind]
						for _, x := range []string{ext, "png", "pdf"} {
							nativePNG := x == "png" && slot.svg != nil
							if m.Item("." + x).Disabled(x != ext && !nativePNG && (slot.sourceMode || slot.view == nil)).Chosen() {
								if nativePNG {
									go h.exportSVG(slot.svg, t.Dark, t.Text)
								} else {
									go h.exportView(slot.view, item, x)
								}
							}
						}
					})
				}
				if onExpand != nil {
					if canvasIconBtn(c, "expand", l.StageFull(), false, false).Clicked() {
						onExpand()
					}
				}
			})

		}
		if floating {
			defer toolbar()
		} else {
			toolbar()
			ui.Divider(c)
		}
		// Full-bleed edge-to-edge viewport (0 extra padding, 0 inner border).
		if slot.sourceMode {
			ui.Scroll(c).FillWidth().MaxHeight(t.Rem(24)).Background(t.Background).Padding(t.Space(3.5)).Children(func() {
				ui.Text(c, item.Canvas.Source).Font("monospace").FontSize(t.Rem(.82)).Selectable()
			})
			return
		}
		if slot.svg != nil && !streaming {
			ui.Image(c, slot.svg).FillWidth().Height(height).Fit(ui.Contain)
			return
		}
		if slot.frozen {
			preview := ui.Box(c).FillWidth().Height(height).Background(t.Surface).Center()
			preview.Children(func() {
				var img ui.ImageSource
				if slot.snapshot != nil && slot.dark == t.Dark {
					img = slot.snapshot
				} else if h.win != nil && h.store.Thumbnails != nil {
					thumb := ui.Local(preview, "snapshot", func() native.Thumbnail { return native.Thumbnail{} })
					img = thumb.Load(h.store.Thumbnails, h.win.Update, item.InstanceID, item.Revision, t.Dark)
				}
				if img != nil {
					ui.Image(c, img).Absolute().Left(0).Top(0).Fill().Fit(ui.Contain)
				}
				ui.Row(c).Gap(6).Children(func() {
					if ui.Button(c, l.StageActivate()).Clicked() {
						slot.frozen = false
						slot.snapshot = nil
						c.Invalidate()
					}
					if onExpand != nil && ui.Button(c, l.StageOpen()).Clicked() {
						onExpand()
					}
				})
			})
			return
		}
		if slot.view != nil {
			h.syncInline(slot, item, streaming, t)
			d, _ := h.Protocol.docFor(slot.view.Page())
			ui.WebView(c, slot.view).FillWidth().Height(height)
			h.errorBanner(c, d)
			return
		}
		if !streaming {
			ui.Box(c).FillWidth().Height(height).Center().Children(func() {
				if h.win != nil && h.capturing > 0 {
					ui.Spinner(c)
				} else {
					ui.Text(c, item.Fallback)
				}
			})
			return
		}
		if streaming {
			// Headless / no-WebView fallback while streaming.
			tail := strings.TrimSpace(item.Canvas.Source)
			if len(tail) > 240 {
				tail = "…" + tail[len(tail)-240:]
			}
			if tail != "" {
				ui.Box(c).FillWidth().Padding(t.Space(3)).Background(t.Background).Children(func() {
					ui.Text(c, tail).Font("monospace").FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				})
			}
		}
	})
}
