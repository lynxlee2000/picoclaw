package stage

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	native "github.com/sipeed/picoclaw/app/internal/ui/surface"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/a2ui"
)

type stageCursor struct {
	revision string
	offset   int
	state    native.State
}

func (h *Controller) View(c *ui.Context, _ theme.Palette, full *bool, closeStage func()) {
	item := h.store.StageItem()
	if item == nil {
		return
	}
	l := locales.In(c.Locale())
	pane := ui.Column(c.Key(item.SurfaceID)).Fill().Padding(c.Theme().Space(3))
	cursor := ui.Local(pane, "version", func() stageCursor { return stageCursor{} })
	if cursor.revision != item.Revision {
		*cursor = stageCursor{revision: item.Revision}
	}
	pane.Gap(c.Theme().Space(2)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(c.Theme().Space(1)).Children(func() {
			ui.Text(c, item.SurfaceID).Grow(1).MinWidth(0).Ellipsis("…")
			if n := len(item.Versions); n > 0 {
				if message.InlineAction(c.Key("previous"), "arrow-left", l.StagePrevious(), cursor.offset >= n) {
					cursor.offset++
				}
				ui.Text(c, fmt.Sprintf("%d / %d", n+1-cursor.offset, n+1)).FontFeatures("tnum").TextColor(c.Theme().TextMuted)
				if message.InlineAction(c.Key("next"), "arrow-right", l.StageNext(), cursor.offset == 0) {
					cursor.offset--
				}
			}
			label := l.StageFull()
			if *full {
				label = l.StageExit()
			}
			if ui.Button(c, label).Clicked() {
				*full = !*full
			}
			if ui.Button(c, l.StageClose()).Clicked() {
				closeStage()
			}
		})
		if cursor.offset > 0 {
			ui.Text(c, l.StageReadOnly()).Role(ui.RoleStatus)
		}
		if h.notice != "" {
			ui.Text(c, h.notice).Role(ui.RoleStatus)
		}
		ui.Scroll(c).FillWidth().Grow(1).Children(func() {
			if cursor.offset > 0 && cursor.offset <= len(item.Versions) {
				v := item.Versions[cursor.offset-1]
				prior := a2ui.Surface{SurfaceID: item.SurfaceID, Revision: v.Revision, Messages: v.Messages}
				state := &cursor.state
				native.View(c, state, native.Options{Item: &prior, ReadOnly: true, InStage: true})
				return
			}
			native.View(c, &h.state, native.Options{Item: item, Media: h.store.StageMediaReader(item), Web: h, InStage: true, OnAction: func(a client.Action) {
				if _, e := h.store.SendAction(a); e != nil {
					c.Toast(l.ChatCardUnavailable())
				}
			}})
		})
	})
}
