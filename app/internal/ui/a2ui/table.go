package a2ui

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/locales"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

type tableRow struct {
	idx       int
	raw       any
	cells     []string
	sortValue float64
}

type tableWidgetState struct {
	list       ui.ListState
	sort       ui.SortOrder
	selected   int
	details    bool
	cacheEpoch uint64
	cacheSort  ui.SortOrder
	cacheValid bool
	cachedCols []proto.TableColumnSpec
	cachedRows []tableRow
}

// A model may format a numeric column before sending it. Accept grouped
// thousands only when every group is well formed. Leave labels, dates and
// decimal-comma text intact. The original text is always used for display.
var groupedNumber = regexp.MustCompile(`^[+-]?[0-9]{1,3}(,[0-9]{3})+(\.[0-9]+)?$`)

func tableNumber(text string) (float64, bool) {
	text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), "%"))
	if strings.Contains(text, ",") {
		if !groupedNumber.MatchString(text) {
			return 0, false
		}
		text = strings.ReplaceAll(text, ",", "")
	}
	v, err := strconv.ParseFloat(text, 64)
	return v, err == nil && !math.IsInf(v, 0) && !math.IsNaN(v)
}

func (p *passContext) renderTable(c *ui.Context, comp proto.Component, scope string) {
	t := c.Theme()
	title := strings.TrimSpace(p.surf.ResolveString(comp.Props["title"], scope))
	key := widgetKey{comp.ID, scope, comp.Component}
	ts, _ := p.st.widgets[key].(*tableWidgetState)
	if ts == nil {
		ts = &tableWidgetState{selected: -1}
		ts.list.Selected = &ts.selected
		ts.list.Sort = &ts.sort
		p.st.widgets[key] = ts
	}

	var colSpecs []proto.TableColumnSpec
	var rows []tableRow
	if ts.cacheValid && ts.cacheEpoch == p.st.dataEpoch && ts.cacheSort == ts.sort {
		colSpecs = ts.cachedCols
		rows = ts.cachedRows
	} else {
		colSpecs = proto.ParseTableColumns(comp.Props["columns"])
		rawRows := p.surf.ResolveValue(comp.Props["rows"], scope)
		rowSlice, _ := rawRows.([]any)

		// Derive columns from first object row if columns omitted.
		if len(colSpecs) == 0 && len(rowSlice) > 0 {
			if m, ok := rowSlice[0].(map[string]any); ok {
				keys := make([]string, 0, len(m))
				for k := range m {
					keys = append(keys, k)
				}
				slices.Sort(keys)
				for _, k := range keys {
					colSpecs = append(colSpecs, proto.TableColumnSpec{ID: k, Title: k, Sortable: true})
				}
			}
		}
		if len(colSpecs) == 0 {
			return
		}

		rows = make([]tableRow, 0, len(rowSlice))
		for i, item := range rowSlice {
			cells := make([]string, len(colSpecs))
			switch r := item.(type) {
			case map[string]any:
				for ci, cs := range colSpecs {
					if v, ok := r[cs.ID]; ok {
						cells[ci] = p.surf.ResolveString(v, scope)
					}
				}
			case []any:
				for ci := range colSpecs {
					if ci < len(r) {
						cells[ci] = p.surf.ResolveString(r[ci], scope)
					}
				}
			}
			rows = append(rows, tableRow{idx: i, raw: item, cells: cells})
		}

		// Apply active sort order.
		if ts.sort.Column != "" {
			colIdx := slices.IndexFunc(colSpecs, func(cs proto.TableColumnSpec) bool {
				return cs.ID == ts.sort.Column || p.surf.ResolveString(cs.Title, scope) == ts.sort.Column
			})
			if colIdx >= 0 {
				// Use a single ordering for the whole column. Pairwise switching
				// between lexical and numeric order is not transitive.
				numeric := true
				for i := range rows {
					v, ok := tableNumber(rows[i].cells[colIdx])
					if !ok {
						numeric = false
						break
					}
					rows[i].sortValue = v
				}
				slices.SortStableFunc(rows, func(a, b tableRow) int {
					var d int
					if numeric {
						d = cmp.Compare(a.sortValue, b.sortValue)
					} else {
						d = strings.Compare(a.cells[colIdx], b.cells[colIdx])
					}
					if ts.sort.Descending {
						return -d
					}
					return d
				})
			}
		}
		ts.cachedCols = colSpecs
		ts.cachedRows = rows
		ts.cacheEpoch = p.st.dataEpoch
		ts.cacheSort = ts.sort
		ts.cacheValid = true
	}
	if len(colSpecs) == 0 {
		return
	}

	wrap := ui.Column(c.Key(p.key(comp.ID, scope, "table-wrap"))).FillWidth().MinWidth(0).Gap(t.Space(1.5))
	p.applyWeight(wrap, comp)
	p.applyAccessibility(wrap, comp, scope)
	room := availableWidth(c, wrap) - 2 // one DIP border on each side
	font := t.FontSize
	if room < t.Rem(29) {
		font = t.Rem(.88)
	}
	// Size from the header and a bounded sample. A narrow numeric column
	// shouldn't force its neighbour to truncate a complete time or price.
	const sampleRows = 12
	measure := func(text string, weight int) float32 {
		if len(text) > 128 {
			return t.Rem(14)
		}
		w, _ := c.MeasureText(0, ui.Span{Text: text, Size: font, Weight: weight})
		return min(t.Rem(14), float32(math.Ceil(float64(w)))+t.Space(5)+1)
	}
	cols := make([]ui.TableColumn, len(colSpecs))
	var required float32
	for i, cs := range colSpecs {
		align := ui.Start
		switch cs.Align {
		case "center":
			align = ui.Center
		case "end":
			align = ui.End
		}
		heading := p.surf.ResolveString(cs.Title, scope)
		minimum := max(t.Space(15), measure(heading, 600))
		for _, row := range rows[:min(sampleRows, len(rows))] {
			minimum = max(minimum, measure(row.cells[i], 400))
		}
		required += minimum
		cols[i] = ui.TableColumn{
			ID:       cs.ID,
			Title:    heading,
			MinWidth: minimum,
			Align:    align,
			Sortable: cs.Sortable,
		}
	}

	striped := true
	if s, ok := comp.Props["striped"].(bool); ok {
		striped = s
	}
	if striped {
		ts.list.CellsStyle = ui.CellsStyle{Stripe: t.Text.Alpha(0.035)}
	} else {
		ts.list.CellsStyle = ui.CellsStyle{}
	}
	ts.list.Key = func(i int) any { return rows[i].idx }
	lines := 1
	ts.list.RowHeight = t.Space(8)
	if required > room {
		// Allow a second line before resorting to the table's native
		// horizontal scroll for headings that cannot fit side by side.
		lines = 2
		ts.list.RowHeight = t.Space(12)
		for i := range cols {
			cols[i].MinWidth = measure(cols[i].Title, 600)
		}
	}
	_, height := c.Size()
	top, _, bottom, _ := c.SafeArea()
	// Reserve space for the rest of the card and the chat composer.
	maxRows := max(3, int((height-top-bottom)*.5/ts.list.RowHeight))
	visibleRows := max(1, min(len(rows), maxRows))
	tableHeight := float32(visibleRows)*ts.list.RowHeight + t.Space(10)

	wrap.Children(func() {
		if title != "" {
			ui.Text(c, title).Bold().FontSize(t.Rem(1.0))
		}
		var submit bool
		frame := ui.Column(c).FillWidth().Height(tableHeight).
			Background(t.Surface).Radius(t.Radius).Border(1, t.Border).Clip()
		frame.Children(func() {
			tbl := ui.Table(c.Key(p.key(comp.ID, scope, "table")), &ts.list, cols, len(rows), func(row, col int) {
				text := rows[row].cells[col]
				cell := ui.Text(c, text).FontFeatures("tnum").MinWidth(0).MaxLines(lines)
				if cell.Truncated() {
					cell.Tooltip(text)
				}
			}).Grow(1).FillWidth().FontSize(font)
			if title != "" {
				tbl.Label(title)
			}
			submit = tbl.Submitted()
		})
		if ts.selected < 0 || ts.selected >= len(rows) {
			return
		}
		row := rows[ts.selected]
		l := locales.In(c.Locale())
		// Touch and keyboard users can inspect and copy a full row without
		// hovering a truncated cell or triggering its action.
		ui.Collapsible(c.Key(p.key(comp.ID, scope, "details")), l.CardRowDetails(), &ts.details, func() {
			ui.Column(c).FillWidth().Gap(t.Space(2)).Children(func() {
				for i, col := range cols {
					ui.Column(c.Key(i)).FillWidth().Children(func() {
						ui.Text(c, col.Title).TextColor(t.TextMuted).FontSize(t.Rem(.86))
						ui.Text(c, row.cells[i]).Selectable().MinWidth(0)
					})
				}
			})
		}).FillWidth()
		if act, ok := proto.ParseAction(comp.Props["action"]); ok {
			if act.Event != nil {
				label := cmp.Or(p.surf.ResolveString(comp.Props["selectLabel"], scope), l.CardChoose())
				btn := ui.Button(c.Key(p.key(comp.ID, scope, "table-submit")), label).Disabled(p.opts.Pending).Busy(p.opts.Pending)
				submit = submit || btn.Clicked()
				if submit {
					act.Event = act.Event.WithTableRow(row.idx, row.raw)
				}
			}
			if submit {
				p.dispatchAction(comp.ID, act, scope)
			}
		}
	})
}
