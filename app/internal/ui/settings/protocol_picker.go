package settings

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (v *View) keyPreviews() []string {
	f := &v.form
	for _, a := range v.data.Accounts {
		if a.ID == f.id && f.auth == "api_key" && a.AuthType == f.auth && protocol.ProtocolFamily(a.Protocol) == protocol.ProtocolFamily(f.protocol) && a.APIBase == strings.TrimRight(strings.TrimSpace(f.address), "/") {
			return a.KeyPreviews
		}
	}
	return nil
}

func (v *View) brandInitial(c *ui.Context, name string, size float32) {
	initial, _ := utf8.DecodeRuneInString(name)
	if initial == utf8.RuneError {
		initial = '?'
	}
	ui.Box(c).Size(size, size).Shrink(0).Radius(size * .28).Center().Background(v.palette.Brand.Alpha(.11)).Children(func() {
		ui.Text(c, strings.ToUpper(string(initial))).FontSize(size * .58).FontWeight(650).TextColor(v.palette.Brand)
	})
}

func (v *View) protocolPicker(c *ui.Context, selected string, vendors []client.ProtocolChoice, choices []string, choose func(int)) {
	t := c.Theme()
	label := v.t("UpstreamSource")
	selectBox := ui.SelectBase(c.Key(label), &selected)
	row := func(id, name string) {
		_, mark := icons.ProtocolMark(id)
		size := t.Space(5)
		if mark != nil {
			ui.Image(c, mark).Size(size, size).Shrink(0).TextColor(v.palette.Text)
		} else {
			v.brandInitial(c, id, size)
		}
		ui.Text(c, name).Grow(1).MinWidth(0).SingleLine().FontSize(t.Rem(.94))
	}
	trigger := selectBox.Trigger.Label(label).Disabled(v.busy).FillWidth().Height(t.Space(10)).Radius(t.Space(2.5)).Border(1, v.palette.LineStrong).AlignItems(ui.Center).Gap(t.Space(2)).PaddingX(t.Space(3))
	trigger.Children(func() {
		row(v.form.protocol, selected)
		icons.Draw(c, "chev-down", t.Space(4), t.TextMuted)
	})
	selectBox.Popup(func(panel ui.Element) {
		panel.Background(v.palette.Surface).Radius(t.Space(3)).Border(1, v.palette.Line).Padding(t.Space(1)).Shadow(0, 5, 20, 0, v.palette.Shadow)
		ui.Scroll(c).FillWidth().MaxHeight(t.Space(65)).Shrink(1).MinHeight(0).Children(func() {
			for i, name := range choices {
				item := selectBox.Item(name).Label(name).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).PaddingX(t.Space(2.5)).MinHeight(t.Space(9)).Radius(t.Space(2))
				if item.Highlighted() || item.Hovered() {
					item.Background(v.palette.Brand.Alpha(.1))
				}
				item.Children(func() {
					row(vendors[i].ID, name)
					if name == selected {
						icons.Draw(c, "check", t.Space(4), v.palette.Brand)
					}
				})
			}
		})
	})
	if trigger.Changed() {
		if i := slices.Index(choices, selected); i >= 0 {
			choose(i)
		}
	}
}

// Only offer formats advertised by this Gateway. OAuth uses a dedicated adapter.
func (v *View) protocolVariant(c *ui.Context) {
	f := &v.form
	if f.auth == "oauth" {
		return
	}
	family := protocol.ProtocolFamily(f.protocol)
	formats := protocol.GenericChatFormats(f.protocol)
	selected := f.protocol
	if len(formats) > 0 {
		selected = f.chatFormat
		if selected == "" {
			selected = "openai"
		}
	}
	var ids, labels []string
	for _, p := range v.data.Protocols {
		if len(formats) > 0 {
			if !slices.Contains(formats, p.ID) {
				continue
			}
		} else if protocol.ProtocolFamily(p.ID) != family {
			continue
		}
		label := p.Name
		switch p.ID {
		case "openai", "alibaba-coding":
			label = "OpenAI Compatible"
		case "anthropic":
			label = "Anthropic (OpenAI Compatible)"
		case "anthropic-messages", "alibaba-coding-anthropic":
			label = "Anthropic Messages"
		}
		ids = append(ids, p.ID)
		labels = append(labels, label)
	}
	index := slices.Index(ids, selected)
	if len(ids) < 2 || index < 0 {
		return
	}
	ui.Text(c, v.t("Protocol")).FontSize(c.Theme().Rem(.9)).FontWeight(550)
	v.selectValue(c, v.t("Protocol"), labels[index], labels, 0, v.busy, func(i int) {
		next := ids[i]
		if len(formats) > 0 {
			f.chatFormat = next
			return
		}
		if f.address != "" && f.address == v.protocolBase(f.protocol) {
			if base := v.protocolBase(next); base != f.address {
				f.address = base
				f.keyView = keyViewState{}
				f.secret = ""
				f.override = nil
			}
		}
		f.protocol = next
	})
}
