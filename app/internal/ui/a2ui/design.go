package a2ui

import "github.com/egoist/mygo/ui"

// cardDesign is resolved per surface from the client's theme and actual
// chat width. The model provides semantics and hierarchy, never pixel sizes.
type cardDesign struct {
	compact                              bool
	inset, radius, tileInset, tileRadius float32
	sectionGap, itemGap, tightGap        float32
	heading                              [6]float32
	caption, metric                      float32
}

func designFor(t *ui.Theme, width float32) cardDesign {
	d := cardDesign{
		compact:    width < t.Rem(29),
		inset:      t.Space(5),
		radius:     t.Radius * 1.5,
		tileInset:  t.Space(3.5),
		tileRadius: t.Radius * 1.1,
		sectionGap: t.Space(4),
		itemGap:    t.Space(2.5),
		tightGap:   t.Space(1.25),
		heading:    [6]float32{0, 1.75, 1.4, 1.16, 1.03, .95},
		caption:    t.Rem(.87),
		metric:     t.Rem(1.65),
	}
	if d.compact {
		d.inset = t.Space(3.5)
		d.tileInset = t.Space(2.5)
		d.sectionGap = t.Space(3)
		d.itemGap = t.Space(2)
		d.heading[1], d.heading[2] = 1.42, 1.24
		d.metric = t.Rem(1.45)
	}
	return d
}

func (d cardDesign) frame(el ui.Element, t *ui.Theme, nested bool) {
	el.FillWidth().MinWidth(0).Background(t.Surface).Border(1, t.Text.Alpha(.105))
	if nested {
		el.Radius(d.tileRadius)
		return
	}
	el.Radius(d.radius).Shadow(0, t.Space(.5), t.Space(2.5), 0, ui.RGBA(0, 0, 0, .045))
}

// Fit whole cells, preferring even rows over a single orphan when possible.
func gridColumns(width, gap, minimum float32, count, limit int) int {
	room := int((width + gap) / (minimum + gap))
	n := max(1, min(count, limit, room))
	if n > 2 && count%n == 1 && count%(n-1) == 0 {
		n--
	}
	return n
}
