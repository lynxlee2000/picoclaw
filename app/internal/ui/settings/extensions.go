package settings

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
)

func (v *View) changeTools(tools map[string]any) { v.patch(map[string]any{"tools": tools}) }
func (v *View) serverConfig(name string, fields any) {
	v.changeTools(map[string]any{"mcp": map[string]any{"servers": map[string]any{name: fields}}})
}

func (v *View) mcp(c *ui.Context) {
	t := c.Theme()
	state := v.data.MCP
	v.card(c, "plug", v.t("MCP"), func() {
		v.toggle(c, true, v.t("MCPOn"), v.t("MCPHint"), state.Enabled, v.locked(), func(on bool) {
			v.changeTools(map[string]any{"mcp": map[string]any{"enabled": on}})
		})
		v.toggle(c, false, v.t("Discover"), v.t("DiscoverHint"), state.Discovery, v.locked() || !state.Enabled, func(on bool) {
			v.changeTools(map[string]any{"mcp": map[string]any{"discovery": map[string]bool{"enabled": on}}})
		})
	})
	v.filterBar(c, v.t("SearchServer"), func() {
		if message.Action(c, "refresh", v.t("Refresh"), v.busy) {
			v.reload()
		}
		if v.data.Admin && withIcon(c, ui.PrimaryButton(c, ""), "plus", v.t("ServerAdd")).Height(t.Space(10.5)).Disabled(v.busy).Clicked() {
			v.serverForm(nil)
		}
	})
}

func (v *View) serverRow(c *ui.Context, server client.MCPServer, first bool) {
	t := c.Theme()
	key := map[string]string{"connected": "Connected", "connecting": "Connecting", "error": "ConnectError", "idle": "Standby", "disabled": "Disabled"}[server.Status]
	if key == "" {
		key = "Disconnected"
	}
	icon := "plug"
	if server.Transport == "stdio" {
		icon = "terminal"
	}
	v.line(c, first, false).Gap(t.Space(2)).Children(func() {
		if v.extensionLink(c, icon, server.Name, serverTransport(server.Transport), v.t(key), v.t("ServerTools"), fmt.Sprintf("%s · %d", v.t("ServerTools"), len(server.Tools))) {
			v.form = formState{open: true, id: server.Name, title: server.Name, kind: "serverInfo"}
		}
		on := server.Enabled
		if settingSwitch(c, v.t("Enable")+" "+server.Name, &on, v.locked() || !v.data.MCP.Enabled).Changed() {
			v.serverConfig(server.Name, map[string]any{"enabled": on})
		}
		if v.data.Admin {
			v.more(c, server.Name, func(menu *ui.Menu) {
				if menu.Item(v.t("ServerEdit")).Icon(icons.Menu("sliders")).Chosen() {
					v.serverForm(&server)
				}
				if menu.Item(v.t("Delete")).Icon(icons.Menu("trash")).Danger().Chosen() {
					v.confirm(v.t("ServerDelete"), server.Name, v.t("Delete"), func() { v.serverConfig(server.Name, nil) })
				}
			})
		}
	})
	if server.Error != "" {
		v.warning(c, server.Error)
		ui.Box(c).Height(t.Space(3))
	}
}

func (v *View) emptyMatches(c *ui.Context, icon, label string) {
	if strings.TrimSpace(v.filter) != "" {
		icon, label = "search", "NoResult"
	}
	v.empty(c, icon, v.t(label), nil)
}

func (v *View) extensionLink(c *ui.Context, glyph, name, tag, detail, label, action string) bool {
	t := c.Theme()
	button := ui.ButtonBase(c.Key("open")).Grow(1).MinWidth(0).Justify(ui.Start).AlignItems(ui.Center).
		Gap(t.Space(3)).Radius(t.Radius).Label(label).Description(name).Disabled(v.busy)
	ink := t.TextMuted
	if button.Hovered() || button.Pressed() {
		ink = v.palette.Brand
	}
	if v.compact {
		button.Gap(t.Space(1.75))
	}
	button.Children(func() {
		size := t.Space(10.25)
		if v.compact {
			size = t.Space(8)
		}
		v.tile(c, glyph, size)
		ui.Column(c).MinWidth(0).Grow(1).Gap(t.Space(1.25)).Children(func() {
			ui.Row(c).FillWidth().Gap(t.Space(1.75)).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, name).MaxWidthPercent(100).FontWeight(550).LineHeight(1.45).MaxLines(2).Tooltip(name)
				if tag != "" {
					v.badge(c, tag).MaxWidthPercent(100)
				}
			})
			if detail != "" {
				ui.Text(c, detail).FontSize(t.Rem(.87)).TextColor(t.TextMuted).FillWidth().LineHeight(1.45).MaxLines(2)
			}
		})
		if !v.compact {
			ui.Text(c, action).TextColor(ink).FontSize(t.Rem(.87)).SingleLine()
		}
		icons.Draw(c, "chev-r", t.Space(4), ink)
	})
	return button.Clicked()
}

func (v *View) serverForm(s *client.MCPServer) {
	f := formState{open: true, title: v.t("ServerAdd"), kind: "server", protocol: "http", choice: v.t("Follow")}
	if s != nil {
		f.id = s.Name
		f.name = s.Name
		f.title = v.t("ServerEdit")
		f.protocol = s.Transport
		f.lazy = s.Lazy
		f.address = s.URL
		if f.protocol == "stdio" {
			f.address = s.Command
			f.details = strings.Join(s.Args, "\n")
		}
		if f.protocol == "streamable-http" {
			f.protocol = "http"
		}
		if s.Deferred != nil {
			f.choice = v.t("Always")
			if *s.Deferred {
				f.choice = v.t("Deferred")
			}
		}
	}
	v.form = f
}
func (v *View) source(src string) string {
	key := map[string]string{"workspace": "Workspace", "global": "GlobalSkill", "builtin": "Builtin", "plugin": "Plugin"}[src]
	if key == "" {
		return src
	}
	return v.t(key)
}
func skillPath(item client.Skill) string { return "skills/" + url.PathEscape(item.Name) }
func skillQuery(item client.Skill) string {
	return "?" + url.Values{"source": {item.Source}, "id": {item.ID}, "revision": {item.Revision}}.Encode()
}
func (v *View) skills(c *ui.Context) {
	t := c.Theme()
	v.card(c, "sparkle", v.t("Skills"), func() {
		v.toggle(c, true, v.t("FindTools"), v.t("FindHint"), v.data.FindSkills, v.locked(), func(on bool) { v.changeTools(map[string]any{"find_skills": map[string]bool{"enabled": on}}) })
		v.toggle(c, false, v.t("InstallTools"), v.t("InstallHint"), v.data.InstallSkills, v.locked(), func(on bool) { v.changeTools(map[string]any{"install_skill": map[string]bool{"enabled": on}}) })
	})
	if v.filterBar(c, v.t("SkillsFilter"), func() {
		if withIcon(c, ui.Button(c, ""), "globe", v.t("Find")).Height(t.Space(10.5)).Disabled(v.busy || !v.data.FindSkills || strings.TrimSpace(v.filter) == "").Clicked() {
			query := v.filter
			v.run(false, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
				var items []client.SkillMatch
				_, err := g.Request(ctx, "GET", "/v1/skills/search?q="+url.QueryEscape(query), nil, &items, "")
				return func() {
					if v.filter != query {
						return
					}
					v.matches = items
					if len(items) == 0 {
						v.notice = v.t("NoResult")
					}
				}, err
			})
		}
		if v.data.Admin && withIcon(c, ui.PrimaryButton(c, ""), "plus", v.t("Import")).Height(t.Space(10.5)).Disabled(v.busy).Clicked() {
			v.form = formState{open: true, title: v.t("Import"), kind: "import"}
		}
	}).Changed() {
		v.matches = nil
	}

	if len(v.matches) > 0 {
		v.card(c, "search", v.t("Find"), func() {
			for i, item := range v.matches {
				v.row(c.Key(i), i == 0, item.Slug, item.Registry+" · "+item.Description, true, func() {
					if withIcon(c, ui.Button(c, ""), "download", v.t("Install")).Disabled(v.locked() || !v.data.InstallSkills).Clicked() {
						v.confirm(v.t("Install"), item.Slug+" · "+item.Registry, v.t("Install"), func() {
							v.save("POST", "skills/install", map[string]string{"slug": item.Slug, "registry": item.Registry}, func() { v.matches = nil })
						})
					}
				})
			}
		})
	}
}

func (v *View) skillRow(c *ui.Context, item client.Skill, first bool) {
	t := c.Theme()
	v.line(c, first, false).Gap(t.Space(2)).Children(func() {
		if v.extensionLink(c, skillIcon(item), item.Name, v.source(item.Source), item.Description, v.t("Check"), v.t("Check")) {
			v.skillDetail(item)
		}
		v.skillToggle(c, item)
		if item.CanDelete && v.data.Admin {
			v.more(c, item.Name, func(menu *ui.Menu) {
				if menu.Item(v.t("Check")).Icon(icons.Menu("book")).Chosen() {
					v.skillDetail(item)
				}
				if menu.Item(v.t("Delete")).Icon(icons.Menu("trash")).Danger().Chosen() {
					v.confirm(v.t("DeleteSkill"), item.Name, v.t("Delete"), func() { v.save("DELETE", skillPath(item)+skillQuery(item), nil, nil) })
				}
			})
		}
	})
}

func skillIcon(s client.Skill) string {
	switch s.Name {
	case "weather":
		return "weather"
	case "github":
		return "branch"
	case "cron":
		return "clock"
	case "tmux":
		return "terminal"
	}
	switch s.Source {
	case "workspace":
		return "folder"
	case "plugin":
		return "plug"
	case "builtin":
		return "sparkle"
	}
	return "book"
}

func (v *View) skillDetail(item client.Skill) {
	if v.busy {
		return
	}
	v.problem = ""
	v.form = formState{open: true, id: item.ID, title: item.Name, input: item.Description, kind: "detail", pending: true}
	v.run(false, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		var d client.SkillDetail
		_, err := g.Request(ctx, "GET", "/v1/"+skillPath(item)+skillQuery(item), nil, &d, "")
		return func() {
			v.form.pending = false
			v.form.details, v.form.body = d.Content, d.Body
		}, err
	})
}

func (v *View) skillToggle(c *ui.Context, s client.Skill) {
	enabled := s.Enabled
	if settingSwitch(c, v.t("Enable")+" "+s.Name, &enabled, v.locked()).Changed() {
		tag := v.data.ETag
		v.run(true, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
			err := g.ApplySettings(ctx, "PATCH", skillPath(s)+"/enabled"+skillQuery(s), map[string]bool{"enabled": enabled}, tag)
			return v.reload, err
		})
	}
}

func (v *View) extensionFields(c *ui.Context) {
	f := &v.form
	t := c.Theme()
	switch f.kind {
	case "server":
		if f.id == "" {
			v.field(c, "Server", &f.name, "", false)
		} else {
			ui.Text(c, f.name).Bold()
		}
		ui.Text(c, v.t("Transport"))
		if ui.Select(c, &f.protocol, []string{"http", "sse", "stdio"}).FillWidth().Label(v.t("Transport")).Changed() {
			f.address = ""
		}
		if f.protocol == "stdio" {
			v.warning(c, v.t("ServerWarning"))
			v.field(c, "Command", &f.address, "", false)
			v.revealEditor(ui.TextArea(c, &f.details).Height(t.Space(20)).FillWidth().Label(v.t("Arguments")).Placeholder(v.t("Arguments")))
			v.toggle(c, true, v.t("Lazy"), "", f.lazy, false, func(b bool) { f.lazy = b })
		} else {
			v.field(c, "ServiceURL", &f.address, "https://…/mcp", false)
		}
		ui.Text(c, v.t("ToolsPolicy"))
		ui.Select(c, &f.choice, []string{v.t("Follow"), v.t("Deferred"), v.t("Always")}).FillWidth().Label(v.t("ToolsPolicy"))
	case "serverInfo":
		for _, server := range v.data.MCP.Servers {
			if server.Name == f.id {
				v.serverDetails(c, server)
				return
			}
		}
		v.hint(c, v.t("NoServers"))
	case "import":
		v.field(c, "SkillName", &f.name, "", false)
		if v.PickSkill != nil && withIcon(c, ui.Button(c, ""), "folder", v.t("OpenFile")+" · SKILL.md / ZIP").Disabled(v.locked()).Clicked() {
			v.chooseSkillFile()
		}
		if f.archive != nil {
			v.hint(c, f.file)
		} else {
			v.revealEditor(ui.TextArea(c, &f.details).Label(v.t("Contents")).Placeholder(v.t("Contents")).FillWidth().Height(t.Space(42)))
		}
	case "detail":
		if f.input != "" {
			v.hint(c, f.input)
		}
		if f.pending {
			if v.busy {
				v.loadingSkill(c)
			} else if withIcon(c, ui.Button(c, ""), "refresh", v.t("Retry")).Clicked() {
				for _, item := range v.data.Skills {
					if item.ID == f.id {
						v.skillDetail(item)
						break
					}
				}
			}
			return
		}
		v.segments(c, f.title, &f.tab, false, v.t("Read"), v.t("Markdown"))
		if f.details == "" {
			v.hint(c, v.t("NoContent"))
			return
		}
		if f.tab == 1 {
			ui.Text(c, f.details).Selectable().FillWidth()
		} else if strings.TrimSpace(f.body) != "" {
			markdown.View(c, f.body, &v.markdown)
		} else if f.input == "" {
			v.hint(c, v.t("NoContent"))
		}
	}
}
func (v *View) submitExtension() {
	f := &v.form
	name := strings.TrimSpace(f.name)
	if name == "" {
		v.problem = v.t("Failed")
		return
	}
	if f.kind == "import" {
		content, etag, file := f.archive, v.data.ETag, f.file
		if content == nil {
			file = "SKILL.md"
			content = []byte(f.details)
		}
		if len(content) == 0 {
			v.problem = v.t("NoContent")
			return
		}
		v.run(true, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
			err := g.ImportSkill(ctx, name, file, content, etag)
			return func() { v.form = formState{}; v.reload() }, err
		})
		return
	}
	if f.id == "" && slices.ContainsFunc(v.data.MCP.Servers, func(m client.MCPServer) bool { return m.Name == name }) {
		v.problem = v.t("Failed")
		return
	}
	fields := map[string]any{"type": f.protocol}
	if f.id == "" {
		fields["enabled"] = false
	}
	if f.protocol == "stdio" {
		fields["command"] = strings.TrimSpace(f.address)
		fields["url"] = nil
		fields["args"] = strings.FieldsFunc(f.details, func(r rune) bool { return r == '\n' || r == '\r' })
		fields["lazy"] = f.lazy
	} else {
		fields["url"] = strings.TrimSpace(f.address)
		fields["command"] = nil
		fields["args"] = nil
		fields["lazy"] = nil
	}
	fields["deferred"] = nil
	if f.choice != v.t("Follow") {
		fields["deferred"] = f.choice == v.t("Deferred")
	}
	v.serverConfig(name, fields)
}

func (v *View) chooseSkillFile() {
	pick, title := v.PickSkill, v.t("OpenFile")
	v.run(false, func(ctx context.Context, _ *client.GatewayClient) (func(), error) {
		files, err := pick(title)
		if err != nil || len(files) == 0 {
			return nil, err
		}
		path := files[0]
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".zip" && ext != ".md" {
			return nil, errors.New("invalid skill file")
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		limit := int64(1 << 20)
		if ext == ".zip" {
			limit = 16 << 20
		}
		data, err := io.ReadAll(io.LimitReader(f, limit+1))
		if err != nil || int64(len(data)) > limit || len(data) == 0 {
			return nil, errors.New("invalid skill size")
		}
		return func() {
			if !v.form.open || v.form.kind != "import" {
				return
			}
			v.form.file = filepath.Base(path)
			v.form.archive = nil
			if ext == ".zip" {
				v.form.archive = data
				v.form.details = ""
				if v.form.name == "" {
					v.form.name = strings.TrimSuffix(v.form.file, filepath.Ext(v.form.file))
				}
				return
			}
			v.form.details = string(data)
			if v.form.name == "" {
				for i, line := range strings.Split(v.form.details, "\n") {
					if i > 0 && strings.TrimSpace(line) == "---" {
						break
					}
					if name, ok := strings.CutPrefix(line, "name:"); ok {
						v.form.name = strings.Trim(strings.TrimSpace(name), "'\"")
						break
					}
				}
			}
		}, ctx.Err()
	})
}
