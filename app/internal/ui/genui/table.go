package genui

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	model "github.com/sipeed/picoclaw/pkg/genui"
)

func (r renderer) table(c *ui.Context, n *node) {
	w, t := n.w, r.t
	rows, cols := list(n.p["rows"]), list(n.p["columns"])
	if len(cols) == 0 {
		return
	}
	if yes(n.p["searchable"]) || len(rows) > 8 {
		ui.SearchField(c, &w.search).FillWidth()
	}
	if w.table == nil {
		w.index = -1
		w.table = &ui.ListState{Sort: &w.sort}
	}
	state := w.table
	columns := make([]ui.TableColumn, len(cols))
	keys := make([]string, len(cols))
	state.RowHeight = t.Space(10)
	if yes(n.p["compact"]) {
		state.RowHeight = t.Space(8)
	}
	for j, raw := range cols {
		col := obj(raw)
		keys[j] = cmp.Or(str(col["key"]), str(col["field"]), str(raw))
		title := optionLabel(raw)
		if col != nil && strings.HasPrefix(title, "map[") {
			title = keys[j]
		}
		a := str(col["align"])
		if a == "" && (col["type"] == "number" || col["type"] == "percent") {
			a = "end"
		}
		if col["type"] == "sparkline" || col["type"] == "progress" {
			state.RowHeight = max(state.RowHeight, t.Rem(2.9))
		}
		columns[j] = ui.TableColumn{
			ID: strconv.Itoa(j), Title: title, Align: align(a),
			Width: float32(num(col["width"], 0)), MinWidth: t.Rem(6),
			Sortable: yes(n.p["sortable"]) || yes(col["sortable"]),
		}
	}
	cell := func(i, j int) any {
		if a := list(rows[i]); j < len(a) {
			return a[j]
		}
		return obj(rows[i])[keys[j]]
	}
	query := strings.ToLower(strings.TrimSpace(w.search))
	visible := make([]int, 0, len(rows))
	for i := range rows {
		for j := range cols {
			if query == "" || strings.Contains(strings.ToLower(str(cell(i, j))), query) {
				visible = append(visible, i)
				break
			}
		}
	}
	if j, err := strconv.Atoi(w.sort.Column); err == nil && j >= 0 && j < len(cols) {
		slices.SortStableFunc(visible, func(a, b int) int {
			x, y := cell(a, j), cell(b, j)
			if m := obj(x); m != nil {
				x = m["value"]
			}
			if m := obj(y); m != nil {
				y = m["value"]
			}
			d := cmp.Compare(num(x, 0), num(y, 0))
			if d == 0 {
				d = strings.Compare(str(x), str(y))
			}
			if w.sort.Descending {
				return -d
			}
			return d
		})
	}
	state.Key = func(i int) any { return visible[i] }
	value := func(i int) any { return itemValue(obj(rows[i]), n.s("rowKey"), i) }
	path := n.s("path")
	if path != "" || n.Action != nil {
		state.Selected = &w.index
	}
	if path != "" {
		selected := n.value()
		state.Choose(slices.IndexFunc(visible, func(i int) bool { return sameSelection(selected, value(i)) }))
	}
	before := w.index
	clicked := -1
	table := ui.Table(c, state, columns, len(visible), func(i, j int) {
		box := ui.Column(c).FillWidth().MinWidth(0).AlignItems(columns[j].Align)
		box.Children(func() { r.tableCell(c, cell(visible[i], j), obj(cols[j]), w, i == w.index && state.Emphasized(c)) })
		if n.Action != nil && box.RowClicked() {
			clicked = i
		}
	}).FillWidth().Height(t.Space(8) + float32(min(len(visible), 10))*state.RowHeight).Label(cmp.Or(str(resolve(n.scope, n.Accessibility["label"])), "Table"))
	if table.Submitted() {
		clicked = w.index
	}
	if clicked >= 0 && clicked < len(visible) {
		i := visible[clicked]
		r.pick(c, n, rows[i], i, value(i))
	} else if w.index != before && w.index >= 0 && w.index < len(visible) {
		r.set(c, path, value(visible[w.index]))
	}
}

func (r renderer) tableCell(c *ui.Context, x any, col props, w *widget, emphasized bool) {
	m := obj(x)
	kind := strings.ToLower(cmp.Or(str(m["type"]), str(col["type"])))
	if nested := obj(m["props"]); nested != nil {
		m = nested
	}
	if m != nil {
		x = m["value"]
	}
	text := cmp.Or(str(m["text"]), str(x))
	tone := cmp.Or(str(m["tone"]), str(col["tone"]))
	r.accent = r.color(tone)
	if emphasized {
		r.accent = r.t.AccentText
	}
	switch kind {
	case "badge":
		r.badge(c, text, str(m["style"]), r.accent)
		return
	case "progress":
		if m == nil {
			m = props{"value": x}
		}
		r.progress(c, m)
		return
	case "sparkline":
		ui.Box(c).FillWidth().PaddingY(r.t.Space(1)).Children(func() {
			r.chart(c, props{"kind": "sparkline", "data": x}, w)
		})
		return
	case "link":
		if url := model.LinkURL(cmp.Or(str(m["url"]), str(x))); url != "" {
			// Route through the host callback after applying the same URL policy as actions.
			if ui.Link(c, cmp.Or(text, url), "").TextColor(r.accent).SingleLine().Clicked() {
				r.open(c, url)
			}
			return
		}
	case "number", "percent":
		if v := num(x, math.NaN()); !math.IsNaN(v) {
			precision := int(max(-1, min(12, num(col["precision"], -1))))
			suffix := str(col["unit"])
			if kind == "percent" {
				v *= 100
				suffix = "%" + suffix
			}
			text = strconv.FormatFloat(v, 'f', precision, 64) + suffix
		}
	}
	e := ui.Text(c, text).SingleLine().Ellipsis("…").FontFeatures("tnum")
	if tone != "" {
		e.TextColor(r.accent)
	}
}
