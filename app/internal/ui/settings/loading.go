package settings

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// Only a new page without a snapshot needs placeholders. Keep the previous
// controls in place during a refresh, including a read-back after a write.
func (v *View) loading(c *ui.Context) {
	t := c.Theme()
	root := ui.Column(c.Key("loading")).FillWidth().Gap(t.Space(5.75)).
		Role(ui.RoleStatus).Label(v.t("Loading")).IgnoreInput(true)
	ink := v.loadingInk(c, root)
	block := func(height float32) ui.Element {
		return ui.Box(c).Height(t.Space(height)).Radius(t.Space(2)).Background(ink)
	}
	toolbar := func() {
		bar := ui.Row(c).FillWidth().Gap(t.Space(2.5))
		stack := v.compact && v.page != Accounts
		if stack {
			bar.Column()
		}
		bar.Children(func() {
			search := block(10.5)
			if stack {
				search.FillWidth()
			} else {
				search.Grow(1)
			}
			block(10.5).Width(t.Space(26)).AlignSelf(ui.End)
		})
	}
	// The same line layout stacks wide controls under their labels on phones.
	line := func(first bool, width, height float32, list, twoLines bool) {
		wide := !list && width > 11
		v.line(c, first, wide).Children(func() {
			if list {
				block(10).Width(t.Space(10))
			}
			copy := ui.Column(c).MinWidth(0).Gap(t.Space(2.5)).PaddingY(t.Space(1))
			if v.compact && wide {
				copy.FillWidth()
			} else {
				copy.Grow(1)
			}
			copy.Children(func() {
				block(3.75).WidthPercent(40).MaxWidth(t.Space(37))
				block(3.25).WidthPercent(86)
				if twoLines {
					block(2.5).WidthPercent(28)
				}
			})
			control := block(height).Width(t.Space(width)).MaxWidthPercent(100)
			if v.compact && wide && height >= 10 {
				control.FillWidth()
			}
			if !wide {
				control.Radius(t.Space(3))
			}
		})
	}
	switchRow := func(first bool) { line(first, 10.5, 6, false, false) }
	list := func(count int) {
		v.panel(c).PaddingY(0).Children(func() {
			for i := range count {
				line(i == 0, 10.5, 6, true, false)
			}
		})
	}
	root.Children(func() {
		switch v.page {
		case Voice:
			width, _ := c.Size()
			wrap := width < 1120 && !v.narrow || v.compact
			v.card(c, "mic", v.t("Voice"), func() {
				line(true, 69, 11.25, false, wrap)
				if v.voiceMode != "local" {
					line(false, 66, 10, false, wrap)
				}
			})
			if v.voiceMode != "cloud" {
				v.card(c, "monitor", v.t("Local"), func() {
					line(true, 44, 4, false, false)
					line(false, 38, 10, false, false)
					switchRow(false)
					line(false, 44, 10, false, false)
				})
			}
		case Models:
			v.card(c, "image", v.t("Images"), func() {
				line(true, 66, 10, false, false)
				line(false, 66, 10, false, false)
				switchRow(false)
			})
			v.card(c, "messages", v.t("Conversations"), func() {
				line(true, 66, 10, false, false)
				line(false, 66, 10, false, false)
				line(false, 25, 8.5, false, false)
				line(false, 25, 8.5, false, false)
			})
		case Accounts:
			toolbar()
			for range 3 {
				list(1)
			}
		case Tools, Skills:
			page := pages[v.page]
			v.card(c, page.icon, v.t(page.label), func() {
				switchRow(true)
				switchRow(false)
			})
			toolbar()
			list(4)
		}
	})
}

func (v *View) loadingInk(c *ui.Context, root ui.Element) ui.Color {
	ink := v.palette.LineStrong
	if !c.Preferences().ReduceMotion {
		ink = ink.Alpha(.48 + .52*root.Loop("pulse", 1600*time.Millisecond, ui.Bounce(ui.EaseInOut)))
	}
	return ink
}

func (v *View) loadingSkill(c *ui.Context) {
	t := c.Theme()
	root := ui.Column(c.Key("skill-loading")).FillWidth().Gap(t.Space(3)).PaddingY(t.Space(2)).
		Role(ui.RoleStatus).Label(v.t("LoadingSkill")).IgnoreInput(true)
	ink := v.loadingInk(c, root)
	root.Children(func() {
		for i, w := range []float32{43, 96, 84, 72, 92, 55} {
			bar := ui.Box(c).WidthPercent(w).Height(t.Space(3)).Radius(t.Space(1.5)).Background(ink)
			if i == 0 {
				bar.Height(t.Space(5)).MarginBottom(t.Space(2))
			}
		}
	})
}
