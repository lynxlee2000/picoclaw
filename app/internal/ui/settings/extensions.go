package settings

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/locales"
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
	if v.mcpLogin != "" && v.data.Admin {
		v.mcpOAuthPanel(c)
	}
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
	needsLogin := server.OAuth != nil && !server.OAuthSaved && (server.Error == "" || strings.Contains(server.Error, "MCP OAuth authorization required"))
	detail := v.t(key)
	if server.OAuth != nil {
		auth := "MissingKey"
		if server.OAuthSaved {
			auth = "Configured"
		}
		detail += " · OAuth " + v.t(auth)
		if needsLogin {
			detail = "OAuth · " + v.t("MissingKey")
		}
	}
	icon := "plug"
	if server.Transport == "stdio" {
		icon = "terminal"
	}
	v.line(c, first, false).Gap(t.Space(2)).Children(func() {
		if v.extensionLink(c, func(size float32) { v.tile(c, icon, size) }, server.Name, serverTransport(server.Transport), detail, v.t("ServerTools"), fmt.Sprintf("%s · %d", v.t("ServerTools"), len(server.Tools))) {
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
				if server.OAuth != nil {
					if server.OAuthSaved {
						if menu.Item(v.t("Logout")).Icon(icons.Menu("log-out")).Chosen() {
							v.confirm(v.t("Logout"), server.Name, v.t("Logout"), func() { v.mcpAuthorize(server.Name, "logout") })
						}
					} else if !needsLogin && menu.Item(v.t("Login")).Icon(icons.Menu("lock")).Chosen() {
						v.mcpAuthorize(server.Name, "login")
					}
				}
				menu.Separator()
				if menu.Item(v.t("Delete")).Icon(icons.Menu("trash")).Danger().Chosen() {
					v.confirm(v.t("ServerDelete"), server.Name, v.t("Delete"), func() { v.serverConfig(server.Name, nil) })
				}
			})
		}
	})
	if needsLogin && v.data.Admin && v.mcpLogin != server.Name {
		if ui.PrimaryButton(c.Key("authorize"), v.t("Login")).Disabled(v.busy || v.mcpLogin != "").MarginBottom(t.Space(2)).Clicked() {
			v.mcpAuthorize(server.Name, "login")
		}
	}
	if server.Error != "" && !needsLogin {
		v.warning(c, server.Error)
		ui.Spacer(c).Grow(0).Height(t.Space(3))
	}
}

func (v *View) emptyMatches(c *ui.Context, icon, label string) {
	if strings.TrimSpace(v.filter) != "" {
		icon, label = "search", "NoResult"
	}
	v.empty(c, icon, v.t(label), nil)
}

func (v *View) extensionLink(c *ui.Context, renderTile func(float32), name, tag, detail, label, action string) bool {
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
		renderTile(size)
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
		if !v.compact && action != "" {
			ui.Text(c, action).TextColor(ink).FontSize(t.Rem(.87)).SingleLine()
		}
		icons.Draw(c, "chev-r", t.Space(4), ink)
	})
	return button.Clicked()
}

func (v *View) serverForm(s *client.MCPServer) {
	f := formState{open: true, title: v.t("ServerAdd"), kind: "server", protocol: "http", choice: "follow"}
	if s != nil {
		f.id = s.Name
		f.name = s.Name
		f.title = v.t("ServerEdit")
		f.protocol = s.Transport
		f.lazy = s.Lazy
		if o := s.OAuth; o != nil {
			f.mcpOAuth = true
			f.clientID, f.issuer, f.scopes = o.ClientID, o.Issuer, strings.Join(o.Scopes, " ")
			if o.CallbackPort != 0 {
				f.callbackPort = strconv.Itoa(o.CallbackPort)
			}
		}
		f.address = s.URL
		if f.protocol == "stdio" {
			f.address = s.Command
			f.details = strings.Join(s.Args, "\n")
		}
		if f.protocol == "streamable-http" {
			f.protocol = "http"
		}
		if s.Deferred != nil {
			f.choice = "always"
			if *s.Deferred {
				f.choice = "deferred"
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
	var clicked bool
	label := v.t("SkillsFilter")
	if v.data.FindSkills {
		label = v.t("SkillsRemoteFilter")
	}
	search := v.filterBar(c, label, func() {
		clicked = withIcon(c, ui.Button(c, ""), "globe", v.t("Find")).Height(t.Space(10.5)).Disabled(v.busy || !v.data.FindSkills || strings.TrimSpace(v.filter) == "").Clicked()
		if v.data.Admin && withIcon(c, ui.PrimaryButton(c, ""), "plus", v.t("Import")).Height(t.Space(10.5)).Disabled(v.busy).Clicked() {
			v.form = formState{open: true, title: v.t("Import"), kind: "import"}
		}
	})
	if search.Changed() {
		v.matches = nil
	}
	query := strings.TrimSpace(v.filter)
	if (clicked || search.Submitted()) && !v.busy && v.data.FindSkills && query != "" {
		v.problem, v.notice = "", ""
		v.run(false, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
			var items []client.SkillMatch
			_, err := g.Request(ctx, "GET", "/v1/skills/search?q="+url.QueryEscape(query), nil, &items, "")
			return func() {
				if strings.TrimSpace(v.filter) != query {
					return
				}
				v.matches = items
				if len(items) == 0 {
					v.notice = v.t("NoResult")
				}
			}, err
		})
	}
	if len(v.matches) > 0 {
		v.card(c, "search", v.t("Find"), func() {
			for i, item := range v.matches {
				v.skillMatch(c.Key("match:"+item.Registry+":"+cmp.Or(item.Slug, item.Name)), item, i == 0)
			}
		})
	}
}

func registryLabel(name string) string {
	switch name {
	case "clawhub":
		return "ClawHub"
	case "github":
		return "GitHub"
	}
	return name
}

func skillReference(slug, owner, version string) string {
	if owner != "" && !strings.HasPrefix(slug, owner+"/") {
		slug = owner + "/" + slug
	}
	if version != "" && version != "latest" {
		slug += " · " + version
	}
	return slug
}

func (v *View) skillSource(item client.Skill) string {
	if item.Registry != "" {
		return registryLabel(item.Registry)
	}
	if item.OriginKind == "manual" {
		return v.t("ManualSkill")
	}
	if item.PluginID != "" {
		return v.source(item.Source) + " · " + item.PluginID
	}
	return v.source(item.Source)
}

func (v *View) skillMatch(c *ui.Context, item client.SkillMatch, first bool) {
	t := c.Theme()
	title := item.Name
	if title == "" {
		title = item.Slug
	}
	ref := skillReference(item.Slug, item.Owner, item.Version)
	source := registryLabel(item.Registry)
	v.line(c, first, true).Children(func() {
		copy := ui.Column(c).Gap(t.Space(1.25))
		if v.compact {
			copy.FillWidth()
		} else {
			copy.Grow(1).MinWidth(0)
		}
		copy.Children(func() {
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
				ui.Text(c, title).FontWeight(600).MaxWidthPercent(100)
				if source != "" {
					v.badge(c, source).MaxWidthPercent(100)
				}
			})
			if u, err := url.Parse(item.URL); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil {
				ui.Link(c, ref, item.URL).Tooltip(item.URL).FontSize(t.Rem(.87)).TextColor(v.palette.Brand).MaxWidthPercent(100)
			} else {
				ui.Text(c, ref).FontSize(t.Rem(.87)).TextColor(v.palette.TextMuted).FillWidth().Selectable()
			}
			if item.Description != "" {
				ui.Text(c, item.Description).FontSize(t.Rem(.9)).TextColor(v.palette.TextMuted).FillWidth().LineHeight(1.45).MaxLines(3).Tooltip(item.Description)
			}
			var stats []string
			if item.Downloads > 0 {
				stats = append(stats, locales.In(v.locale).PrefSkillDownloads(fmt.Sprint(item.Downloads)))
			}
			if item.UpdatedAt > 0 {
				stats = append(stats, locales.In(v.locale).PrefSkillUpdated(time.UnixMilli(item.UpdatedAt).Format(time.DateOnly)))
			}
			v.hint(c, strings.Join(stats, " · "))
		})
		installed := slices.ContainsFunc(v.data.Skills, func(s client.Skill) bool { return s.Registry == item.Registry && s.Slug == item.Slug && s.Slug != "" })
		if installed {
			v.badge(c, v.t("Installed"))
			return
		}
		if withIcon(c, ui.Button(c, ""), "download", v.t("Install")).Disabled(v.locked() || !v.data.InstallSkills).Clicked() {
			v.confirm(v.t("Install"), source+" · "+ref, v.t("Install"), func() {
				v.save("POST", "skills/install", map[string]string{"slug": item.Slug, "registry": item.Registry}, func() { v.matches = nil })
			})
		}
	})
}

func (v *View) skillRow(c *ui.Context, item client.Skill, first bool) {
	t := c.Theme()
	v.line(c, first, false).Gap(t.Space(2)).Children(func() {
		detail := item.Description
		if item.Slug != "" {
			detail = strings.TrimSpace(skillReference(item.Slug, "", item.Version) + "\n" + detail)
		}
		if v.extensionLink(c, func(size float32) { v.skillTile(c, item, size) }, item.Name, v.skillSource(item), detail, v.t("Check"), "") {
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

type skillLogoEntry struct {
	image ui.ImageSource
}

func skillLogoKey(s client.Skill) string {
	return s.ID + "\x00" + s.Revision
}

func (v *View) skillLogo(s client.Skill) ui.ImageSource {
	if !s.HasLogo || len(v.skillLogos) == 0 {
		return nil
	}
	return v.skillLogos[skillLogoKey(s)].image
}

func (v *View) cancelSkillLogos() {
	if v.skillLogosCancel != nil {
		v.skillLogosCancel()
		v.skillLogosCancel = nil
	}
	v.skillLogosGen++
}

func (v *View) loadSkillLogos(items []client.Skill) {
	keep := make(map[string]struct{}, len(items))
	var missing []client.Skill
	for _, item := range items {
		if !item.HasLogo {
			continue
		}
		key := skillLogoKey(item)
		keep[key] = struct{}{}
		if _, cached := v.skillLogos[key]; !cached {
			missing = append(missing, item)
		}
	}
	for key := range v.skillLogos {
		if _, ok := keep[key]; !ok {
			delete(v.skillLogos, key)
		}
	}
	if len(missing) == 0 || v.store == nil || !v.gateway.Connection.Available() {
		return
	}
	v.cancelSkillLogos()
	ctx, cancel := context.WithCancel(context.Background())
	v.skillLogosCancel = cancel
	gen := v.skillLogosGen
	v.store.SettingsWork(ctx, v.gateway.Connection, func(workCtx context.Context, g *client.GatewayClient) (func(), error) {
		loaded := make(map[string]ui.ImageSource, len(missing))
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4)
		for _, item := range missing {
			if workCtx.Err() != nil {
				break
			}
			wg.Add(1)
			go func(skill client.Skill) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-workCtx.Done():
					return
				}
				defer func() { <-sem }()
				data, err := g.SkillLogo(workCtx, skill)
				var img ui.ImageSource
				cacheable := err == nil
				if err == nil && workCtx.Err() == nil {
					img = icons.DecodeLogo(data)
				} else if api, ok := errors.AsType[*client.APIError](err); ok && api.Status == http.StatusNotFound {
					cacheable = true
				}
				if cacheable && workCtx.Err() == nil {
					mu.Lock()
					loaded[skillLogoKey(skill)] = img
					mu.Unlock()
				}
			}(item)
		}
		wg.Wait()
		return func() {
			if ctx.Err() != nil || gen != v.skillLogosGen {
				return
			}
			v.skillLogosCancel = nil
			if v.skillLogos == nil {
				v.skillLogos = make(map[string]skillLogoEntry, len(loaded))
			}
			for key, img := range loaded {
				v.skillLogos[key] = skillLogoEntry{image: img}
			}
			v.refreshUI()
		}, nil
	}, func(error) {
		cancel()
	})
}

func (v *View) skillTile(c *ui.Context, item client.Skill, size float32) {
	if logo := v.skillLogo(item); logo != nil {
		icons.DrawLogoTile(c, logo, size, v.palette.Surface2, v.palette.Text)
		return
	}
	v.tile(c, skillIcon(item), size)
}

func skillIcon(s client.Skill) string {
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
		v.problem = ""
		v.notice = ""
		v.run(true, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
			err := g.ApplySettings(ctx, "PATCH", skillPath(s)+"/enabled"+skillQuery(s), map[string]bool{"enabled": enabled}, tag)
			return func() {
				v.notice = v.t("Saved")
				v.reload()
			}, err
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
			ui.Text(c.Key("server-name"), f.name).Bold()
		}
		ui.Text(c, v.t("Transport"))
		if ui.Select(c.Key("transport"), &f.protocol, []string{"http", "sse", "stdio"}).FillWidth().Label(v.t("Transport")).Disabled(v.busy).Changed() {
			f.address = ""
		}
		if f.protocol == "stdio" {
			ui.Column(c.Key("transport-stdio")).FillWidth().Gap(t.Space(3)).Children(func() {
				v.warning(c, v.t("ServerWarning"))
				v.field(c, "Command", &f.address, "", false)
				v.revealEditor(ui.TextArea(c.Key("args"), &f.details).Height(t.Space(20)).FillWidth().Label(v.t("Arguments")).Placeholder(v.t("Arguments")).Disabled(v.busy))
				v.toggle(c.Key("lazy"), true, v.t("Lazy"), "", f.lazy, v.busy, func(b bool) { f.lazy = b })
			})
		} else {
			ui.Column(c.Key("transport-http")).FillWidth().Gap(t.Space(3)).Children(func() {
				v.field(c, "ServiceURL", &f.address, "https://…/mcp", false)
				v.toggle(c.Key("mcp-oauth"), true, "OAuth", v.t("MCPAuthHint"), f.mcpOAuth, v.busy, func(b bool) { f.mcpOAuth = b })
				if f.mcpOAuth {
					ui.Column(c.Key("mcp-oauth-fields")).FillWidth().Gap(t.Space(3)).Children(func() {
						v.field(c, "MCPClientID", &f.clientID, "", false)
						v.field(c, "MCPIssuer", &f.issuer, "https://…", false)
						v.field(c, "MCPScopes", &f.scopes, "", false)
						v.field(c, "MCPPort", &f.callbackPort, "0", false)
					})
				}
			})
		}
		policyValues := []string{"follow", "deferred", "always"}
		policyLabels := []string{v.t("Follow"), v.t("Deferred"), v.t("Always")}
		policyIdx := max(0, slices.Index(policyValues, f.choice))
		ui.Text(c, v.t("ToolsPolicy"))
		v.selectValue(c.Key("tools-policy"), v.t("ToolsPolicy"), policyLabels[policyIdx], policyLabels, 0, v.busy, func(i int) {
			f.choice = policyValues[i]
		})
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
		if v.PickSkill != nil && withIcon(c, ui.Button(c.Key("choose-skill-file"), ""), "folder", v.t("OpenFile")+" · SKILL.md / ZIP").Disabled(v.locked()).Clicked() {
			v.chooseSkillFile()
		}
		if f.archive != nil {
			v.hint(c, f.file)
		} else {
			v.revealEditor(ui.TextArea(c.Key("import-contents"), &f.details).Label(v.t("Contents")).Placeholder(v.t("Contents")).Disabled(v.busy).FillWidth().Height(t.Space(42)))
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
		for _, item := range v.data.Skills {
			if item.ID == f.id {
				source := v.skillSource(item)
				if item.Slug != "" {
					source += " · " + skillReference(item.Slug, "", item.Version)
				}
				v.hint(c, v.t("Source")+" · "+source)
				break
			}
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
		v.problem = ""
		v.notice = ""
		v.run(true, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
			err := g.ImportSkill(ctx, name, file, content, etag)
			return func() {
				v.notice = v.t("Saved")
				v.form = formState{}
				v.reload()
			}, err
		})
		return
	}
	if f.id == "" && slices.ContainsFunc(v.data.MCP.Servers, func(m client.MCPServer) bool { return m.Name == name }) {
		v.problem = v.t("Failed")
		return
	}
	fields := map[string]any{"type": f.protocol, "oauth": nil}
	if f.protocol != "stdio" && f.mcpOAuth {
		port, err := strconv.Atoi(strings.TrimSpace(f.callbackPort))
		if strings.TrimSpace(f.callbackPort) != "" && (err != nil || port < 0 || port > 65535) {
			v.problem = v.t("BadNumber")
			return
		}
		fields["oauth"] = map[string]any{"client_id": strings.TrimSpace(f.clientID), "issuer": strings.TrimSpace(f.issuer), "scopes": strings.Fields(f.scopes), "callback_port": port}
	}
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
	if f.choice != "follow" {
		fields["deferred"] = f.choice == "deferred"
	}
	v.serverConfig(name, fields)
}

var errBadSkillArchive = errors.New("invalid skill archive")

// chooseSkillFile runs the local OS file picker outside store.SettingsWork so
// browsing local files is not bounded by Gateway connection state or its 45s timeout.
func (v *View) chooseSkillFile() {
	if v.busy || v.PickSkill == nil {
		return
	}
	pick, title := v.PickSkill, v.t("OpenFile")
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel
	v.busy = true
	v.writing = false
	v.readingPage = false
	v.generation++
	gen := v.generation
	v.problem = ""
	go func() {
		files, err := pick(title)
		var (
			baseName string
			archive  []byte
			details  string
		)
		if err == nil && len(files) > 0 && ctx.Err() == nil {
			path := files[0]
			ext := strings.ToLower(filepath.Ext(path))
			if ext != ".zip" && ext != ".md" {
				err = errBadSkillArchive
			} else {
				f, openErr := os.Open(path)
				if openErr != nil {
					err = openErr
				} else {
					limit := int64(1 << 20)
					if ext == ".zip" {
						limit = 16 << 20
					}
					data, readErr := io.ReadAll(io.LimitReader(f, limit+1))
					_ = f.Close()
					if readErr != nil {
						err = readErr
					} else if int64(len(data)) > limit || len(data) == 0 {
						err = errBadSkillArchive
					} else {
						baseName = filepath.Base(path)
						if ext == ".zip" {
							archive = data
						} else {
							details = string(data)
						}
					}
				}
			}
		}
		v.dispatchUI(func() {
			cancel()
			if gen != v.generation {
				return
			}
			v.busy = false
			v.cancel = nil
			if err != nil {
				if errors.Is(err, errBadSkillArchive) {
					v.problem = v.t("BadSkillArchive")
				} else {
					v.problem = v.t("Failed")
				}
				v.refreshUI()
				return
			}
			if baseName == "" || !v.form.open || v.form.kind != "import" {
				v.refreshUI()
				return
			}
			v.form.file = baseName
			v.form.archive = nil
			if archive != nil {
				v.form.archive = archive
				v.form.details = ""
				if v.form.name == "" {
					v.form.name = strings.TrimSuffix(v.form.file, filepath.Ext(v.form.file))
				}
			} else {
				v.form.details = details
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
			}
			v.refreshUI()
		})
	}()
}
