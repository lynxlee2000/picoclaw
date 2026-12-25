package settings

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/locales"
)

func matchesTool(tool client.MCPTool, query string) bool {
	if query == "" || strings.Contains(strings.ToLower(tool.Name+" "+tool.Description), query) {
		return true
	}
	for _, param := range tool.Parameters {
		if strings.Contains(strings.ToLower(param.Name+" "+param.Type+" "+param.Description), query) {
			return true
		}
	}
	return false
}

func (v *View) serverDetails(c *ui.Context, server client.MCPServer) {
	t, f := c.Theme(), &v.form
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		v.badge(c, serverTransport(server.Transport))
		ui.Text(c, v.t("ServerTools")+" · "+strconv.Itoa(len(server.Tools))).FontSize(t.Rem(.86)).TextColor(t.TextMuted).Grow(1)
		if v.data.Admin && message.Action(c, "sliders", v.t("ServerEdit"), v.busy) {
			v.serverForm(&server)
		}
	})
	if len(server.Tools) == 0 {
		v.hint(c, v.t("NoTools"))
		return
	}
	if ui.SearchField(c.Key("tool-search"), &f.input).Label(v.t("FilterTools")).Placeholder(v.t("FilterTools")).FillWidth().Height(t.Space(10)).Changed() {
		f.tab = 0
	}
	query := strings.ToLower(strings.TrimSpace(f.input))
	accordion := ui.AccordionBase(c)
	accordion.Root.FillWidth().Gap(t.Space(2)).Children(func() {
		count := 0
		for _, tool := range server.Tools {
			if !matchesTool(tool, query) {
				continue
			}
			index := count
			count++
			ui.Column(c.Key(tool.Name)).FillWidth().Border(1, v.palette.Line).Radius(t.Radius).Children(func() {
				open := f.tab == index
				item := accordion.Item(&open)
				item.Trigger.Label(tool.Name).Description(tool.Description).FillWidth().Padding(t.Space(3)).
					AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(1)).Children(func() {
						ui.Text(c, tool.Name).FontWeight(600).FillWidth()
						v.hint(c, tool.Description)
					})
					v.badge(c, locales.In(v.locale).PrefArgumentCount(strconv.Itoa(len(tool.Parameters))))
					icons.Draw(c, "chev-down", t.Space(4), t.TextMuted).Rotate(180 * item.Progress())
				})
				if item.Trigger.Changed() {
					f.tab = -1
					if open {
						f.tab = index
					}
				}
				item.Panel(func() { v.toolParameters(c, tool.Parameters) })
			})
		}
		if count == 0 {
			v.hint(c, v.t("NoResult"))
		}
	})
}

func (v *View) toolParameters(c *ui.Context, params []client.MCPParameter) {
	t := c.Theme()
	ui.Column(c).FillWidth().Padding(t.Space(3)).Gap(t.Space(2)).
		BorderWidth(1, 0, 0, 0).BorderColor(v.palette.Line).Children(func() {
		if len(params) == 0 {
			v.hint(c, v.t("NoArgs"))
			return
		}
		ui.Text(c, v.t("ToolParams")).TextColor(t.TextMuted).FontSize(t.Rem(.86))
		for _, param := range params {
			ui.Column(c.Key("param:" + param.Name)).FillWidth().Gap(t.Space(1)).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Wrap().Children(func() {
					ui.Text(c, param.Name).MaxWidthPercent(100).FontWeight(550).Selectable()
					if param.Type != "" {
						v.badge(c, param.Type).MaxWidthPercent(100)
					}
					if param.Required {
						ui.Text(c, v.t("Required")).FontSize(t.Rem(.84)).TextColor(v.palette.Brand)
					} else {
						ui.Text(c, v.t("Optional")).FontSize(t.Rem(.84)).TextColor(t.TextMuted)
					}
				})
				v.hint(c, param.Description)
			})
		}
	})
}

func serverTransport(transport string) string {
	switch transport {
	case "http", "streamable-http":
		return "Streamable HTTP"
	case "sse":
		return "SSE"
	default:
		return transport
	}
}
