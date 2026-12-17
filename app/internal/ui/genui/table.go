package genui

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

func (r renderer) table(c *ui.Context, n *node) {
	w, t := n.w, r.t
	rows, cols := list(n.p["rows"]), list(n.p["columns"])
	if len(cols) == 0 {
		return
	}
	if yes(n.p["searchable"]) || len(rows) > 8 {
		ui.TextInput(c, &w.search).Placeholder("Search").FillWidth()
	}
	type row struct {
		index int
		data  any
	}
	key := func(j int) string { m := obj(cols[j]); return cmp.Or(str(m["key"]), str(m["field"]), str(cols[j])) }
	cell := func(x any, j int) any {
		if a := list(x); j < len(a) {
			return a[j]
		}
		return obj(x)[key(j)]
	}
	var visible []row
	query := strings.ToLower(strings.TrimSpace(w.search))
	for j, x := range rows {
		for k := range cols {
			if query == "" || strings.Contains(strings.ToLower(str(cell(x, k))), query) {
				visible = append(visible, row{j, x})
				break
			}
		}
	}
	if w.sort != "" && w.index < len(cols) && w.sort == key(w.index) {
		slices.SortStableFunc(visible, func(a, b row) int {
			x, y := cell(a.data, w.index), cell(b.data, w.index)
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
			if w.desc {
				return -d
			}
			return d
		})
	}
	width := max(t.Rem(7), r.width/float32(len(cols)))
	ui.ScrollHorizontal(c).FillWidth().Children(func() {
		ui.Column(c).Children(func() {
			ui.Row(c).Background(t.SurfaceHover).Radius(t.Radius).Children(func() {
				for j, x := range cols {
					title := optionLabel(x)
					if obj(x) != nil && strings.HasPrefix(title, "map[") {
						title = key(j)
					}
					if yes(n.p["sortable"]) || yes(obj(x)["sortable"]) {
						if w.sort == key(j) {
							if w.desc {
								title += " ↓"
							} else {
								title += " ↑"
							}
						}
						if ui.Button(c.Key(j), title).Width(width).Clicked() {
							w.desc = w.sort == key(j) && !w.desc
							w.sort = key(j)
							w.index = j
							c.Invalidate()
						}
					} else {
						ui.Text(c.Key(j), title).Width(width).Padding(6).Bold()
					}
				}
			})
			for _, row := range visible {
				var line ui.Element
				if n.Action != nil {
					line = ui.ButtonBase(c.Key(row.index)).Row()
				} else {
					line = ui.Row(c.Key(row.index))
				}
				line.AlignItems(ui.Center).Children(func() {
					for j, col := range cols {
						ui.Column(c.Key(j)).Width(width).Padding(7).AlignItems(ui.Start).Children(func() {
							x := cell(row.data, j)
							m := obj(x)
							kind := cmp.Or(str(m["type"]), str(obj(col)["type"]))
							if m == nil {
								m = props{"value": x}
							}
							if nested := obj(m["props"]); nested != nil {
								m = nested
							}
							text := cmp.Or(str(m["text"]), str(m["value"]))
							switch strings.ToLower(kind) {
							case "badge":
								r.badge(c, text, str(m["style"]), r.color(str(m["tone"])))
							case "progress":
								ui.Column(c).FillWidth().Children(func() { r.progress(c, m) })
							default:
								ui.Text(c, text).SingleLine().Ellipsis("…").FontFeatures("tnum")
							}
						})
					}
				})
				if n.Action != nil && line.Clicked() {
					copy := *n
					copy.scope.Item = row.data
					copy.scope.Index = row.index
					r.act(c, &copy, n.Action)
				}
				ui.Divider(c)
			}
		})
	})
}
