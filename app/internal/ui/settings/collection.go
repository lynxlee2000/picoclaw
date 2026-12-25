package settings

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
)

// One scroll viewport holds the form and its grouped results. Only visible
// rows create controls. Use stable resource IDs, including when filtering.
type collectionRow struct {
	key          string
	index        int
	category     string
	enabledCount int
	totalCount   int
	first, last  bool
	expanded     bool
}

func (v *View) collectionRows() []collectionRow {
	query := strings.ToLower(strings.TrimSpace(v.filter))
	var rows []collectionRow
	switch v.page {
	case Accounts, Models:
		return v.modelRows(query)
	case Skills:
		rows = make([]collectionRow, 0, len(v.data.Skills))
		for i := range v.data.Skills {
			item := &v.data.Skills[i]
			if query != "" && !strings.Contains(strings.ToLower(item.Name+" "+item.Description+" "+v.source(item.Source)+" "+item.Source+" "+v.skillSource(*item)+" "+item.Slug+" "+item.Version), query) {
				continue
			}
			rows = append(rows, collectionRow{key: item.ID, index: i})
		}
	case Tools:
		if v.toolsTab == 0 {
			return v.builtinToolRows(query)
		}
		rows = make([]collectionRow, 0, len(v.data.MCP.Servers))
		for i := range v.data.MCP.Servers {
			server := &v.data.MCP.Servers[i]
			if query != "" && !strings.Contains(strings.ToLower(server.Name+" "+serverTransport(server.Transport)), query) && !slices.ContainsFunc(server.Tools, func(tool client.MCPTool) bool { return matchesTool(tool, query) }) {
				continue
			}
			rows = append(rows, collectionRow{key: server.Name, index: i})
		}
	}
	if len(rows) > 0 {
		rows[0].first = true
		rows[len(rows)-1].last = true
	}
	return rows
}

func (v *View) modelRows(query string) []collectionRow {
	byProvider := make(map[string][]int, len(v.data.Accounts))
	for i := range v.data.Models {
		m := &v.data.Models[i]
		byProvider[m.ProviderID] = append(byProvider[m.ProviderID], i)
	}
	rows := make([]collectionRow, 0, len(v.data.Accounts)+len(v.data.Models))
	for i, a := range v.data.Accounts {
		models := byProvider[a.ID]
		if query != "" && !strings.Contains(strings.ToLower(a.Name+" "+a.APIBase+" "+a.Protocol), query) {
			models = slices.DeleteFunc(models, func(i int) bool {
				m := &v.data.Models[i]
				return !strings.Contains(strings.ToLower(m.UpstreamID+" "+m.Name+" "+m.Metadata.Name), query)
			})
			if len(models) == 0 {
				continue
			}
		}
		if v.page == Models && len(models) == 0 {
			continue
		}
		open := len(rows) == 0
		if v.openProvider != nil {
			open = *v.openProvider == a.ID
		}
		open = open || query != ""
		rows = append(rows, collectionRow{key: "acct:" + a.ID, index: i, first: true, expanded: open})
		if open {
			for _, idx := range models {
				rows = append(rows, collectionRow{key: "model:" + v.data.Models[idx].ID, index: idx})
			}
		}
		rows[len(rows)-1].last = true
	}
	return rows
}

func (v *View) collection(c *ui.Context, gutter, topPad float32) ui.Element {
	page, toolsTab, toolStatus, t := v.page, v.toolsTab, v.toolStatus, c.Theme()
	if page == Accounts && !v.narrow {
		before := v.filter
		ui.Column(c.Key("account-search")).FillWidth().Padding(topPad, gutter, t.Space(2)).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(890).AlignSelf(ui.Center).Children(func() { v.accountSearch(c) })
		})
		topPad = 0
		if before != v.filter {
			v.lists[page].ScrollTo(0, ui.Start)
		}
	}
	rows := v.collectionRows()
	state := &v.lists[page]
	state.MoveAnimation = &ui.Snappy
	n := 1 + len(rows)
	if page == Models && len(rows) > 0 {
		n++
	}
	state.Key = func(i int) any {
		if i == 0 {
			return -1
		}
		if i > len(rows) {
			return -2
		}
		return rows[i-1].key
	}
	return ui.List(c.Key(page), state, n, func(i int) {
		if v.page != page || (page == Tools && (v.toolsTab != toolsTab || v.toolStatus != toolStatus)) {
			return
		}
		v.inCollectionList = true
		defer func() { v.inCollectionList = false }()
		ui.Column(c).FillWidth().MaxWidth(890).AlignSelf(ui.Center).Gap(t.Space(5.75)).Disabled(v.refreshFailed).Children(func() {
			switch {
			case i == 0:
				v.pageContent(c)
				if len(rows) == 0 {
					switch page {
					case Accounts:
						if len(v.data.Accounts) > 0 {
							v.empty(c, "search", v.t("NoResult"), nil)
						}
					case Tools:
						if v.toolsTab == 0 {
							v.emptyMatches(c, "wrench", "NoBuiltinTools")
						} else {
							v.emptyMatches(c, "plug", "NoServers")
						}
					case Skills:
						if len(v.matches) == 0 {
							v.emptyMatches(c, "sparkle", "NoSkills")
						}
					}
				}
			case i > len(rows):
				if withIcon(c, ui.Button(c, ""), "server", v.t("GoAccounts")).MarginTop(t.Space(5.75)).AlignSelf(ui.Start).Clicked() {
					v.deferListAction(c, func() { v.show(Accounts) })
				}
			default:
				v.collectionItem(c, rows[i-1])
			}
		})
	}).Label(v.t(pages[page].label)).Grow(1).MinHeight(0).FillWidth().Padding(topPad, gutter, t.Space(12))
}

func (v *View) collectionItem(c *ui.Context, row collectionRow) {
	// Each row paints its part of the card. Round only the outside corners.
	t := c.Theme()
	card := v.panel(c).PaddingY(0)
	if row.first {
		card.MarginTop(t.Space(5.75))
	}
	if !row.first || !row.last {
		var top, bottom, rt, rb float32
		if row.first {
			top, rt = 1, t.Space(4.25)
		}
		if row.last {
			bottom, rb = 1, t.Space(4.25)
		}
		card.NoShadow().BorderWidth(top, 1, bottom, 1).Radius(rt, rt, rb, rb)
	}
	card.Children(func() {
		switch v.page {
		case Accounts, Models:
			if row.first {
				v.providerHeader(c, v.data.Accounts[row.index], row.expanded, row.last)
			} else {
				v.modelRow(c, v.data.Models[row.index])
			}
		case Skills:
			v.skillRow(c, v.data.Skills[row.index], row.first)
		case Tools:
			if v.toolsTab == 0 {
				if row.first {
					v.toolCategoryHeader(c, row)
				} else {
					v.builtinToolRow(c, v.data.Tools[row.index])
				}
			} else {
				v.serverRow(c, v.data.MCP.Servers[row.index], row.first)
			}
		}
	})
}
