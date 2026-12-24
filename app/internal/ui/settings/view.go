// Package settings renders the same native settings workspace in desktop and
// mobile shells. It owns navigation and edit drafts, never Gateway credentials.
package settings

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/preferences"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/navigation"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/app/resources"
)

const feedbackToast = "settings-feedback"

type Page int

const (
	General Page = iota
	Chat
	Accounts
	Models
	MCP
	Skills
	Voice
	About
)

var pages = []struct {
	label, icon, section string
	keywords             []string
}{
	{"General", "sliders", "", []string{"Appearance", "Color", "Light", "Dark", "System", "Basic", "Language"}},
	{"Chat", "messages", "", []string{"Shortcut", "Stream", "Tools", "Replies"}},
	{"Accounts", "server", "models", []string{"Address", "AccountName", "Auth", "Protocol", "Key", "AddAccount", "GetModels", "Manual", "Probe", "EditAccount"}},
	{"Models", "cube", "models", []string{"Default", "Fallbacks", "Images", "Conversations", "Vision", "Generation", "CurrentParams", "Params", "Temperature", "Output", "Context", "Global", "Thinking", "Timeout", "RPM"}},
	{"MCP", "plug", "mcp", []string{"Discover", "Server", "Command", "Transport", "ServerAdd", "ServerTools", "FilterTools", "ToolParams"}},
	{"Skills", "sparkle", "skills", []string{"Import", "Install", "Source", "Markdown", "FindTools", "InstallTools", "SkillsFilter"}},
	{"Voice", "mic", "voice", []string{"Mode", "Local", "Cloud", "LocalModel", "Device", "Vad", "Idle", "Auto", "AutoMatch"}},
	{"About", "info", "", []string{"Version"}},
}

type Desktop interface {
	TrayAvailable() bool
	SetCloseToTray(bool)
	OpenAtLogin() bool
	SetOpenAtLogin(bool) error
}

// Only sanitized display data is shared between visits to a page. Drafts,
// credentials and detail forms never leave the current view.
type pageSnapshot struct {
	data client.SettingsSnapshot
	at   time.Time
}

// Bursts of navigation reuse a snapshot without more I/O. After that the
// same connection can display it while checking for newer data.
const reuseFor = 5 * time.Second

type View struct {
	// UIKit owns the navigation stack. Desktop and Android render in place.
	PresentDetail, DismissDetail         func()
	permissionsKnown, canRead, canManage bool
	voiceMode                            string
	markdown                             markdown.Options
	Prefs                                *preferences.Preferences
	Desktop                              Desktop
	LoginAvailable                       bool
	openAtLogin                          bool
	OpenURL                              func(string) error
	PickSkill                            func(string) ([]string, error)
	Invalidate                           func()
	store                                *store.AppStore
	active                               bool
	page                                 Page
	detail, narrow, compact, native      bool
	query, filter, locale                string
	search, filterInput                  ui.Handle
	navScroll                            ui.ScrollState
	scroll                               [8]ui.ScrollState
	lists                                [8]ui.ListState
	modelLabels                          map[string]string
	palette                              theme.Palette
	gateway                              store.SettingsState
	refreshAfterEdit                     bool
	loadAfterWrite                       bool
	generation                           uint64
	cancel                               context.CancelFunc
	busy, writing, loaded                bool
	readingPage                          bool
	data                                 client.SettingsSnapshot
	recent                               map[string]pageSnapshot
	notice, problem                      string
	refreshFailed                        bool
	idle                                 string
	idleDue                              time.Time
	idleDirty                            bool
	idleHandle                           ui.Handle
	action                               func()
	ask                                  bool
	askTitle, askMessage, askButton      string
	form                                 formState
	openProvider                         *string // nil selects the first group, an empty ID closes all groups
	openModel, offer                     string
	matches                              []client.SkillMatch
	flow                                 client.OAuthFlow
	version                              string
}

func New(s *store.AppStore, p *preferences.Preferences) *View {
	if p == nil {
		p = preferences.Open("", nil)
	}
	v := &View{Prefs: p, store: s}
	if b, ok := debug.ReadBuildInfo(); ok {
		if b.Main.Version != "" && b.Main.Version != "(devel)" {
			v.version = b.Main.Version
		}
		for _, kv := range b.Settings {
			if kv.Key == "vcs.revision" && len(kv.Value) >= 8 {
				v.version = strings.TrimSpace(v.version + " " + kv.Value[:8])
			}
		}
	}
	return v
}

func (v *View) t(key string) string { return locales.Catalog.Format(v.locale, "pref"+key, nil) }
func (v *View) SetBuildVersion(version string) {
	if version != "" {
		v.version = strings.TrimSpace(version + " " + v.version)
	}
}

func (v *View) Open() {
	v.active = true
	v.detail = false
	v.page = General
	v.query = ""
	v.filter = ""
	v.problem = ""
	v.notice = ""
	if v.store != nil {
		v.Sync(v.store.SettingsState())
	}
}
func (v *View) Close() {
	v.active = false
	v.clearSession()
}
func (v *View) cancelTask() {
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.generation++
	v.busy, v.readingPage = false, false
	v.writing = false
}

func (v *View) clearSession() {
	v.recent = nil
	v.lists = [8]ui.ListState{}
	v.openProvider = nil
	v.voiceMode = ""
	v.resetRemote()
}

func (v *View) resetRemote() {
	v.cancelTask()
	v.loadAfterWrite = false
	v.clearPage()
}

func (v *View) clearPage() {
	v.refreshFailed = false
	v.loaded = false
	v.form = formState{}
	v.data = client.SettingsSnapshot{}
	v.modelLabels = nil
	v.flow = client.OAuthFlow{}
	v.matches = nil
	v.openModel = ""
	v.offer = ""
	v.refreshAfterEdit = false
	v.ask = false
	v.action = nil
	v.idle = ""
	v.idleDirty = false
}

func (v *View) show(page Page) {
	if v.page != page && v.page == Voice && v.idleDirty && !v.busy {
		v.flushIdle(true)
	}
	section := pages[page].section
	if v.page != page {
		// Navigation does not wait for a write. The destination can render
		// immediately, but its read must see the committed revision.
		if v.writing {
			v.clearPage()
			v.loadAfterWrite = true
		} else if !v.readingPage || section != pages[v.page].section {
			// Providers and Models can keep the same in-flight read.
			v.resetRemote()
		}
		v.filter = ""
	}
	v.detail = true
	v.page = page
	if v.PresentDetail != nil {
		v.PresentDetail()
	}
	v.loadPage()
}

func (v *View) loadPage() {
	v.notice, v.problem = "", ""
	section := pages[v.page].section
	if !v.loaded && !v.busy && section != "" {
		if snapshot, ok := v.recent[section]; ok {
			v.display(snapshot.data)
			if time.Since(snapshot.at) < reuseFor {
				return
			}
		}
		v.reload()
	}
}

func (v *View) display(data client.SettingsSnapshot) {
	v.refreshFailed = false
	v.loaded = true
	v.data = data
	v.modelLabels = nil
	v.permissionsKnown, v.canRead, v.canManage = true, data.CanRead, data.Admin
	if v.page == Voice {
		v.voiceMode = data.Audio.Settings.Provider
		if !v.idleDirty {
			v.idle = fmt.Sprint(data.Audio.Settings.IdleTimeoutSeconds)
		}
	}
}

func (v *View) acceptSnapshot(data client.SettingsSnapshot) {
	// A different version or permission scope makes every other page stale,
	// even if the corresponding control event hasn't arrived yet.
	for key, old := range v.recent {
		if old.data.ETag != data.ETag || old.data.Admin != data.Admin || old.data.CanRead != data.CanRead {
			delete(v.recent, key)
		}
	}
	if v.recent == nil {
		v.recent = make(map[string]pageSnapshot)
	}
	v.recent[pages[v.page].section] = pageSnapshot{data: data, at: time.Now()}
	v.display(data)
}

func (v *View) refreshUI() {
	if v.Invalidate != nil {
		v.Invalidate()
	}
}

func (v *View) statusError(err error) string {
	if e, ok := errors.AsType[*client.APIError](err); ok {
		if e.Status == 401 || e.Status == 403 {
			return v.t("Forbidden")
		}
		if e.Status == 412 || e.Status == 428 {
			return v.t("Conflict")
		}
		if len(e.References) > 0 {
			names := make([]string, 0, len(e.References))
			for _, ref := range e.References {
				names = append(names, ref.Path)
			}
			return v.t("InUse") + " · " + strings.Join(names, " · ")
		}
		switch e.Code {
		case "registry_required":
			return v.t("Unsupported")
		case "rolled_back":
			return v.t("RolledBack")
		case "credential_store_locked", "credential_store_unavailable":
			return v.t("Locked")
		case "capability_denied":
			return v.t("Denied")
		case "model_not_eligible":
			return v.t("InvalidModel")
		case "duplicate_model":
			return v.t("Duplicate")
		case "account_probe_unsupported":
			return v.t("NoProbe")
		case "authentication_unavailable":
			return v.t("MissingKey")
		}
		if e.Field != "" {
			return v.t("Failed") + " · " + e.Field
		}
		if e.Code != "" {
			return v.t("Failed") + " · " + e.Code
		}
	}
	return v.t("Failed")
}

type task func(context.Context, *client.GatewayClient) (func(), error)

func (v *View) run(writing bool, work task) {
	if v.busy || v.store == nil || !v.gateway.Connection.Available() || (writing && v.refreshFailed) {
		return
	}
	reading := v.readingPage
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel
	if writing {
		v.recent = nil
	}
	v.busy = true
	v.writing = writing
	v.generation++
	gen := v.generation
	v.store.SettingsWork(ctx, v.gateway.Connection, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		apply, err := work(ctx, g)
		return func() {
			if gen != v.generation {
				return
			}
			v.busy, v.readingPage = false, false
			v.writing = false
			v.cancel = nil
			if err == nil {
				if v.loadAfterWrite {
					v.loadAfterWrite = false
					v.reload()
				} else if apply != nil {
					apply()
				}
			}
		}, err
	}, func(err error) {
		cancel()
		if gen != v.generation {
			return
		}
		v.busy, v.readingPage = false, false
		v.writing = false
		v.cancel = nil
		if err != nil {
			v.notice = ""
			if api, ok := errors.AsType[*client.APIError](err); ok && (api.Status == 401 || api.Status == 403) {
				v.accessDenied(api.Status, reading)
				v.problem = v.statusError(err)
				v.refreshUI()
				return
			}
			if reading && v.loaded {
				// Keep the current rows and scroll anchor for inspection, but
				// don't reuse this revision or submit edits until a fresh read.
				if api, ok := errors.AsType[*client.APIError](err); ok && api.Status == 412 {
					v.recent = nil
				} else {
					delete(v.recent, pages[v.page].section)
				}
				v.refreshFailed = true
				v.refreshUI()
				return
			}
			v.problem = v.statusError(err)
			if writing {
				v.form.secret = ""
				v.form.override = nil
				if v.loadAfterWrite {
					v.loadAfterWrite = false
					v.reload()
					v.refreshUI()
					return
				}
				if v.form.kind == "params" && !v.form.paramDirty {
					for key, saved := range v.form.committed {
						*v.form.values[key] = saved
					}
				}
				if v.page == Voice && !v.idleDirty {
					v.idle = fmt.Sprint(v.data.Audio.Settings.IdleTimeoutSeconds)
				}
				if api, ok := errors.AsType[*client.APIError](err); ok {
					if api.Status == 412 {
						v.form = formState{}
						v.problem = v.t("UpdatedElsewhere")
					} else if api.Code == "model_in_use" && len(api.References) > 0 {
						v.showBindings(api.References)
					}
				}
				// A rejected or rolled-back write may have advanced the ETag.
				// Only read, never retry the write against someone else's version.
				v.reload()
			}
		}
		v.refreshUI()
	})
}

func (v *View) accessDenied(status int, reading bool) {
	if status == 401 {
		v.clearSession()
		v.permissionsKnown, v.canRead, v.canManage = false, false, false
		return
	}
	// A chat-only device can still use audio. A denied settings read must
	// not discard that valid projection or reveal admin-only search terms.
	if reading && v.page != Voice && v.permissionsKnown && !v.canRead && !v.canManage {
		v.resetRemote()
	} else {
		v.clearSession()
	}
	v.permissionsKnown = true
	v.canRead = v.canRead && !reading
	v.canManage = false
}

func (v *View) reload() {
	section := pages[v.page].section
	if section == "" || v.busy || v.store == nil || !v.gateway.Connection.Available() {
		return
	}
	v.refreshAfterEdit = false
	v.readingPage = true
	started := v.gateway
	v.run(false, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		data, err := g.Settings(ctx, section)
		return func() {
			if started.Epoch != v.gateway.Epoch {
				v.reload()
				return
			}
			v.acceptSnapshot(data)
			// Events which arrived after this read started can be newer than
			// its audio response, especially while other resources are pending.
			if v.page == Voice && started.Audio != v.gateway.Audio {
				v.AudioChanged(v.gateway.Audio)
			}
			if v.offer != "" {
				id := v.offer
				v.offer = ""
				if m := v.model(id); m != nil && v.data.Default == "" && slices.Contains(m.Eligible, "chat") {
					v.confirm(v.t("AskDefault"), v.modelLabel(*m), v.t("SetDefault"), func() { v.setChain(id, nil) })
				}
			}
			v.refreshUI()
		}, err
	})
}
func (v *View) save(method, route string, body any, after func()) {
	if v.locked() {
		return
	}
	tag := v.data.ETag
	v.problem = ""
	v.notice = ""
	v.run(true, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		err := g.ApplySettings(ctx, method, route, body, tag)
		return func() {
			v.notice = v.t("Saved")
			v.form = formState{}
			if after != nil {
				after()
			}
			v.reload()
		}, err
	})
}
func (v *View) patch(body any) { v.save("PATCH", "config", body, nil) }
func (v *View) confirm(title, message, button string, action func()) {
	v.askTitle = title
	v.askMessage = message
	v.askButton = button
	v.action = action
	v.ask = true
}

func (v *View) matchesPage(i Page) bool {
	q := strings.ToLower(strings.TrimSpace(v.query))
	if q == "" {
		return true
	}
	p := pages[i]
	parts := []string{v.t(p.label)}
	for _, key := range p.keywords {
		if (v.permissionsKnown || v.gateway.Connection.Available()) && p.section != "" {
			if !v.canRead && i != Voice {
				continue
			}
			if !v.canManage && slices.Contains([]string{"Import", "Install", "Key", "AddAccount", "GetModels", "Manual", "Probe", "EditAccount", "ServerAdd", "Command", "Temperature", "Output", "Context", "Thinking", "Timeout", "RPM"}, key) {
				continue
			}
		}
		if i == Voice && (v.voiceMode == "cloud" && slices.Contains([]string{"LocalModel", "Device", "Vad", "Idle"}, key) || v.voiceMode == "local" && key == "AutoMatch") {
			continue
		}
		parts = append(parts, v.t(key))
	}
	if i == General && v.Desktop != nil {
		if v.LoginAvailable {
			parts = append(parts, v.t("Startup"))
		}
		if v.Desktop.TrayAvailable() {
			parts = append(parts, v.t("Tray"))
		}
	}
	if i == Voice && v.voiceMode != "cloud" {
		parts = append(parts, "Qwen3-ASR VAD CPU GPU")
	}
	return strings.Contains(strings.ToLower(strings.Join(parts, " ")), q)
}

var mark = ui.MustParseSVG(resources.Mark)

func (v *View) Back() bool {
	if v.ask {
		v.ask = false
		v.action = nil
		return true
	}
	if v.form.open {
		v.closeEditor()
		return true
	}
	if v.page == Voice && v.idleDirty && !v.busy {
		v.flushIdle(true)
	}
	if v.writing {
		return true
	}
	if v.narrow && v.detail {
		if v.DismissDetail != nil {
			v.DismissDetail()
		} else {
			v.DetailClosed()
		}
		return true
	}
	return false
}

func (v *View) DetailTitle(locale string) string {
	return locales.Catalog.Format(locale, "pref"+pages[v.page].label, nil)
}

// DetailClosed also handles interactive UIKit pop. Keep the search query
// and scroll position on the list while destroying the sensitive draft.
func (v *View) DetailClosed() {
	if !v.busy {
		if v.form.kind == "params" && v.form.paramDirty {
			v.saveParams(true)
		}
		if v.page == Voice && v.idleDirty {
			v.flushIdle(true)
		}
	}
	if v.writing {
		v.cancel = nil
	} // An already submitted edit finishes on its original connection.
	v.detail = false
	v.resetRemote()
}

func (v *View) RenderNativeList(c *ui.Context, p theme.Palette, back func()) {
	v.render(c, p, true, true, true, back)
}

// Render occupies the whole work area. The Stage and conversation retain their
// own state while this view is mounted.
func (v *View) Render(c *ui.Context, p theme.Palette, narrow, native bool, back func()) {
	v.render(c, p, narrow, native, false, back)
}

func (v *View) render(c *ui.Context, p theme.Palette, narrow, native, listOnly bool, back func()) {
	v.locale = c.Locale()
	// Returning to the list on a narrow desktop releases the detail.
	// Widening makes it visible again without a menu click or a UIKit push.
	if !listOnly && !narrow && !v.detail && v.active && pages[v.page].section != "" {
		v.detail = true
		v.loadPage()
	}
	if v.refreshAfterEdit && !v.busy && !v.form.open && !v.ask && !v.idleDirty {
		v.reload()
	}
	v.palette = p
	v.narrow = narrow
	v.native = native
	width, _ := c.Size()
	v.compact = width < 650
	t := c.Theme()
	leave := func() {
		c.CloseToast(feedbackToast)
		if !v.Back() {
			v.Close()
			back()
		}
	}
	ui.Row(c.Key("settings-root")).Fill().Children(func() {
		if listOnly || !narrow || !v.detail {
			v.navigation(c, leave)
		}
		if !listOnly && (!narrow || v.detail) {
			ui.Column(c.Key("settings-detail")).Grow(1).MinWidth(0).FillHeight().Busy(v.busy).Children(func() {
				top := max(c.TitleBar().Bottom, t.Space(8))
				if native && v.PresentDetail != nil {
					ui.Box(c).FillWidth().Height(t.Space(2))
				} else if narrow {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(navigation.WindowInset(c), t.Space(3), t.Space(2)).Gap(t.Space(2)).DragWindow().Children(func() {
						v.backButton(c, leave)
						ui.Text(c, v.t(pages[v.page].label)).Bold().FontSize(t.Rem(1.15))
					})
				} else {
					ui.Box(c).FillWidth().Height(top).DragWindow()
				}
				gutter := max(t.Space(4), width*.06)
				if narrow {
					gutter = t.Space(4)
				}
				if v.writing && !v.form.open {
					ui.Progress(c, -1).Label(v.t("Applying")).Absolute().Top(top).Left(gutter).Right(gutter).Height(t.Space(.5)).IgnoreInput(true)
				}
				if v.notice != "" && !v.form.open && !v.ask {
					c.AddToast(ui.Toast{ID: feedbackToast, Title: v.notice, Timeout: 1800 * time.Millisecond})
					v.notice = ""
				}
				if v.refreshFailed && !v.form.open {
					ui.Column(c).FillWidth().PaddingX(gutter).PaddingBottom(t.Space(2)).Children(func() { v.refreshWarning(c) })
				}
				if v.loaded && (v.page == Accounts || v.page == Models || v.page == Skills || v.page == MCP) {
					v.collection(c, gutter)
					return
				}
				ui.Scroll(c.Key(v.page)).TrackScroll(&v.scroll[v.page]).Grow(1).MinHeight(0).FillWidth().Padding(t.Space(1), gutter, t.Space(12)).Children(func() {
					ui.Column(c.Key(v.page)).FillWidth().MaxWidth(890).AlignSelf(ui.Center).Gap(t.Space(5.75)).Disabled(v.refreshFailed).Children(func() {
						v.pageContent(c)
					})
				})
			})
		}
	})
	if listOnly {
		return
	}
	if v.form.open {
		v.editor(c)
	}
	if v.ask {
		result := ui.AlertDialog(c.Key("settings-confirm"), &v.ask, v.askTitle, v.askMessage, v.t("Cancel"), v.askButton)
		if result == 1 && v.action != nil {
			fn := v.action
			v.action = nil
			fn()
		} else if !v.ask {
			v.action = nil
		}
	} else if !v.form.open && c.Shortcut(0, ui.KeyEscape) && !v.search.Focused(c) {
		leave()
	}
}

func (v *View) backButton(c *ui.Context, back func()) {
	if navigation.CircleIconButton(c.Key("back"), v.palette, "arrow-left", v.t("Back")).Clicked() {
		back()
	}
}

func (v *View) navigation(c *ui.Context, back func()) {
	p, t := v.palette, c.Theme()
	nav := ui.Column(c.Key("settings-nav")).FillHeight().PaddingX(t.Space(4.75))
	if v.narrow {
		nav.FillWidth()
	} else {
		nav.Width(248).BorderWidth(0, 1, 0, 0).BorderColor(p.Line)
	}
	nav.Children(func() {
		top := t.Space(6)
		if v.narrow {
			top = t.Space(3)
		}
		_, height := c.Size()
		searchTop, searchBottom := t.Space(5.5), t.Space(6)
		if !v.narrow {
			searchTop = max(t.Space(3), t.Space(12)-max(top, navigation.WindowInset(c)))
		}
		if height < t.Space(145) {
			searchTop, searchBottom = t.Space(2.5), t.Space(2.5)
		}
		ui.Box(c).FillWidth().Height(max(top, navigation.WindowInset(c))).DragWindow()
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2.5)).PaddingLeft(t.Space(2.5)).Children(func() {
			ui.Image(c, mark).Size(theme.CircleSize, theme.CircleSize)
			ui.Text(c, "PicoBot").FontSize(t.Rem(1.5)).Bold().TextColor(p.Text)
			ui.Spacer(c)
			if !v.native {
				v.backButton(c, back)
			}
		})
		ui.Box(c).FillWidth().PaddingX(t.Space(.75)).Margin(searchTop, 0, searchBottom).Children(func() {
			search := ui.SearchField(c.Key("settings-search"), &v.query).Bind(&v.search).Label(v.t("Search")).KeyShortcuts(0, ui.KeySlash).Placeholder(v.t("Search")).
				FillWidth().Height(t.Space(10.5)).Radius(t.Space(2.5)).PaddingX(t.Space(2.75))
			if !v.native && !v.narrow && v.query == "" && !search.Focused() {
				ui.Text(c, "/").FontSize(t.Rem(.8)).TextColor(p.TextMuted).SingleLine().IgnoreInput(true).AccessHidden(true).
					Absolute().Right(t.Space(3.5)).Top(t.Space(2.75)).Border(1, p.Line).Radius(t.Space(1)).Padding(1, t.Space(1.25))
			}
			if c.Shortcut(0, ui.KeySlash) && !search.Focused() && !v.filterInput.Focused(c) && !v.form.open && !v.ask && !v.idleHandle.Focused(c) {
				v.search.Focus(c)
			}
		})
		ui.Text(c, locales.In(c.Locale()).Settings()).FontSize(t.Rem(.82)).TextColor(p.TextMuted).PaddingLeft(t.Space(3.5)).MarginBottom(t.Space(2.5))
		ui.Scroll(c.Key("pages")).TrackScroll(&v.navScroll).FillWidth().Grow(1).MinHeight(0).Children(func() {
			navigation.Group(c.Key("settings-pages"), p, func(style navigation.Style) {
				found := false
				for i, item := range pages {
					page := Page(i)
					if !v.matchesPage(page) {
						continue
					}
					found = true
					selected := !v.narrow && v.page == page
					label := v.t(item.label)
					b := ui.ButtonBase(c.Key(page)).FillWidth().MinHeight(t.Space(11)).PaddingX(t.Space(3.5)).
						Gap(t.Space(3.25)).Label(label).AccessSelected(selected)
					ink := style(b, selected)
					b.Children(func() {
						navigation.DrawIcon(c, b, item.icon, ink).Size(t.Space(5), t.Space(5))
						text := ui.Text(c, label).Grow(1).MinWidth(0)
						if selected {
							text.FontWeight(600)
						}
						if v.narrow {
							icons.Draw(c, "chev-r", t.Space(4), ink)
						}
					})
					if b.Clicked() {
						c.CloseToast(feedbackToast)
						v.show(page)
					}
				}
				if !found {
					v.hint(c, v.t("NoMatch"))
				}
			}).FillWidth().Gap(t.Space(.5))
		})
	})
}

func (v *View) Sync(state store.SettingsState) {
	prev := v.gateway
	v.gateway = state
	changed := prev.Connection != state.Connection
	// The device info may predate the last HTTP response. Do not let an
	// unrelated chat notification reapply an older permission grant.
	newScopes := state.PermissionsKnown && (!prev.PermissionsKnown || prev.CanRead != state.CanRead || prev.CanManage != state.CanManage)
	permissionsChanged := newScopes && v.permissionsKnown && (v.canRead != state.CanRead || v.canManage != state.CanManage)
	if changed || permissionsChanged {
		v.clearSession()
		v.notice, v.problem = "", ""
	}
	if changed || newScopes {
		v.permissionsKnown, v.canRead, v.canManage = state.PermissionsKnown, state.CanRead, state.CanManage
	}
	// Each event has a new immutable value. Only consume it once.
	if changed || prev.Audio != state.Audio {
		v.AudioChanged(state.Audio)
	}
	if changed || permissionsChanged || prev.Epoch != state.Epoch {
		v.recent = nil
		if v.active && (!v.narrow || v.detail) && pages[v.page].section != "" {
			v.refreshAfterEdit = true
			if !v.busy && !v.form.open && !v.ask && !v.idleDirty {
				v.reload()
			}
		}
	}
}

func (v *View) ShowModels() { v.show(Models) }

func (v *View) pageContent(c *ui.Context) {
	if v.Prefs.Error != nil {
		v.warning(c, v.t("FailedLocal"))
	}
	if v.problem != "" && !v.form.open {
		v.warning(c, v.problem)
	}
	if pages[v.page].section != "" {
		if !v.loaded {
			if v.busy {
				v.loading(c)
			} else if !v.gateway.Connection.Available() {
				v.empty(c, pages[v.page].icon, v.t("Offline"), nil)
			} else if withIcon(c, ui.Button(c, ""), "refresh", v.t("Retry")).Clicked() {
				v.problem = ""
				v.reload()
			}
			return
		}
		if !v.data.Admin {
			v.hint(c, v.t("ReadOnly"))
		}
	}
	switch v.page {
	case General:
		v.general(c)
	case Chat:
		v.chat(c)
	case Accounts:
		v.accounts(c)
	case Models:
		v.models(c)
	case MCP:
		v.mcp(c)
	case Skills:
		v.skills(c)
	case Voice:
		v.voice(c)
	case About:
		v.about(c)
	}
}
