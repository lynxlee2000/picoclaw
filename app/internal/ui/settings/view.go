// Package settings renders the same native settings workspace in desktop and
// mobile shells. It owns navigation and edit drafts, never Gateway credentials.
package settings

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/preferences"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/modelpicker"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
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
	Devices
	Accounts
	Models
	Tools
	Skills
	Voice
	About
	pageCount
)

var pages = []struct {
	label, icon, section string
	keywords             []string
}{
	{"General", "sliders", "", []string{"Appearance", "Color", "Light", "Dark", "System", "Basic", "Language"}},
	{"Chat", "messages", "", []string{"Shortcut", "Stream", "Tools", "Replies"}},
	{"Devices", "devices", "", []string{"ThisDevice", "PhonesAndComputers", "AddDevice", "RoutesTitle", "RouteLAN", "RouteTailscale", "SignOutGateway"}},
	{"Accounts", "server", "models", []string{"Address", "AccountName", "Auth", "Protocol", "Key", "AddAccount", "GetModels", "Manual", "Probe", "EditAccount"}},
	{"Models", "cube", "models", []string{"Default", "Fallbacks", "Images", "Conversations", "Vision", "Generation", "CurrentParams", "Params", "Temperature", "Output", "Context", "Global", "Thinking", "Timeout", "RPM"}},
	{"ToolsPage", "wrench", "tools", []string{"BuiltinTools", "MCP", "WebSearch", "ExecGuard", "ToolSecurity", "Discover", "Server", "Command", "Transport", "ServerAdd", "ServerTools", "FilterTools", "ToolParams"}},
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

// ExternalNav delegates desktop back/forward history to the host shell so
// navigation flows seamlessly between workspace tabs and settings pages.
type ExternalNav struct {
	OnVisit    func(Page)
	CanBack    func() bool
	CanForward func() bool
	Back       func()
	Forward    func()
}

type View struct {
	// UIKit owns the navigation stack. Desktop and Android render in place.
	PresentDetail, DismissDetail         func()
	Nav                                  *ExternalNav
	OnThemeChange                        func(ui.Point)
	OnExitOrigin                         func(ui.Point)
	DeferClose                           bool
	returnOrigin                         ui.Point
	permissionsKnown, canRead, canManage bool
	voiceMode                            string
	markdown                             markdown.Options
	Prefs                                *preferences.Preferences
	Desktop                              Desktop
	LoginAvailable                       bool
	openAtLogin                          bool
	loginBusy                            bool
	loginGen                             uint64
	OpenURL                              func(string) error
	ReturnFromOAuth                      func()
	PickSkill                            func(string) ([]string, error)
	StartQRScanner                       func(func(string)) (QRScanner, error)
	Invalidate                           func()
	store                                *store.AppStore
	active                               bool
	page                                 Page
	detail, narrow, compact, native      bool
	sidebarCollapsed                     bool
	pendingFocusSearch                   bool
	history                              []Page
	historyIdx                           int
	navDir                               int
	navSeq                               uint64
	query, filter, locale                string
	search, filterInput                  ui.Handle
	mcpCallbackHandle                    ui.Handle
	navScroll                            ui.ScrollState
	scroll                               [pageCount]ui.ScrollState
	lists                                [pageCount]ui.ListState
	inCollectionList                     bool
	pendingListActions                   []func()
	modalVisibleHeight                   float32
	modalRevealFocused                   bool
	dev                                  devicePageState
	modelLabels                          map[string]string
	modelPickers                         map[string]*modelpicker.State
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
	toolsTab                             int     // 0 = Built-in tools, 1 = MCP servers
	toolStatus                           int     // 0 = All, 1 = Enabled, 2 = Disabled, 3 = Blocked
	closedToolCats                       map[string]bool
	offer                                string
	matches                              []client.SkillMatch
	skillLogos                           map[string]skillLogoEntry
	skillLogosCancel                     context.CancelFunc
	skillLogosGen                        uint64
	flow                                 client.OAuthFlow
	mcpLogin, mcpCallback                string
	mcpStop                              context.CancelFunc
	mcpManual                            bool
	mcpAutoOpen                          bool
	mcpFlow                              client.OAuthFlow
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
	v.sidebarCollapsed = false
	v.pendingFocusSearch = false
	v.pendingListActions = nil
	v.history = nil
	v.historyIdx = -1
	v.navDir = 0
	v.navSeq = 0
	v.query = ""
	v.filter = ""
	v.problem = ""
	v.notice = ""
	if v.store != nil {
		v.Sync(v.store.SettingsState())
	}
}

// Shell interface adapters keep shell decoupled from concrete settings types.
func (v *View) AppearancePrefs() (string, int) {
	if v.Prefs == nil {
		return "", 0
	}
	return v.Prefs.Value.Appearance, v.Prefs.Value.Accent
}
func (v *View) GeneralPageID() int                { return int(General) }
func (v *View) ModelsPageID() int                 { return int(Models) }
func (v *View) OpenPageByID(page int, d bool, dir int) { v.OpenPage(Page(page), d, dir) }
func (v *View) SelectPageByID(page int, dir int)  { v.SelectPage(Page(page), dir) }
func (v *View) DeferCloseEnabled() bool           { return v.DeferClose }
func (v *View) SetDeferClose(on bool)             { v.DeferClose = on }
func (v *View) SetOnThemeChange(fn func(ui.Point)) { v.OnThemeChange = fn }
func (v *View) SetOnExitOrigin(fn func(ui.Point))  { v.OnExitOrigin = fn }
func (v *View) SetExternalNav(onVisit func(int), canBack, canForward func() bool, back, forward func()) {
	if onVisit == nil && canBack == nil && canForward == nil && back == nil && forward == nil {
		v.Nav = nil
		return
	}
	var visit func(Page)
	if onVisit != nil {
		visit = func(p Page) { onVisit(int(p)) }
	}
	v.Nav = &ExternalNav{
		OnVisit:    visit,
		CanBack:    canBack,
		CanForward: canForward,
		Back:       back,
		Forward:    forward,
	}
}
func (v *View) Close() {
	v.active = false
	v.pendingFocusSearch = false
	v.clearSession()
}
func (v *View) cancelTask() {
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.cancelSkillLogos()
	v.generation++
	v.busy, v.readingPage = false, false
	v.writing = false
	if v.form.exec != nil {
		v.form.exec.testing = false
	}
}

func (v *View) clearNonDeviceSession() {
	v.recent = nil
	v.lists = [pageCount]ui.ListState{}
	v.pendingListActions = nil
	v.openProvider = nil
	v.toolsTab = 0
	v.toolStatus = 0
	v.closedToolCats = nil
	v.voiceMode = ""
	v.skillLogos = nil
	v.modelPickers = nil
	v.resetRemote()
}

func (v *View) clearSession() {
	v.clearNonDeviceSession()
	v.resetDevicesView()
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
	v.clearMCPLogin()
	v.matches = nil

	v.offer = ""
	v.refreshAfterEdit = false
	v.ask = false
	v.action = nil
	v.idle = ""
	v.idleDirty = false
}

func (v *View) uiDispatcher() func(func()) {
	if v != nil && v.store != nil {
		return v.store.Dispatcher()
	}
	return nil
}

func (v *View) dispatchUI(fn func()) {
	if fn == nil || v == nil {
		return
	}
	if dispatch := v.uiDispatcher(); dispatch != nil {
		dispatch(fn)
		return
	}
	fn()
}

func (v *View) deferListAction(c *ui.Context, fn func()) {
	v.pendingListActions = append(v.pendingListActions, fn)
	c.Invalidate()
}

func (v *View) flushListActions() {
	if len(v.pendingListActions) == 0 {
		return
	}
	actions := v.pendingListActions
	v.pendingListActions = nil
	for _, fn := range actions {
		fn()
	}
}

func (v *View) openExternalURL(target string, allowLocalHTTP bool) {
	if v.OpenURL == nil {
		return
	}
	u, err := url.Parse(target)
	if err != nil || u.User != nil || u.Hostname() == "" {
		return
	}
	allowed := u.Scheme == "https" || (allowLocalHTTP && u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1"))
	if !allowed {
		return
	}
	openURL := v.OpenURL
	page := v.page
	go func() {
		if err := openURL(target); err != nil {
			v.dispatchUI(func() {
				if !v.active || v.page != page {
					return
				}
				v.problem = v.t("Failed")
				v.refreshUI()
			})
		}
	}()
}

func (v *View) Writing() bool { return v.writing }

// ModalOpen reports whether an active confirmation, editor form, or write
// should block window-level navigation shortcuts.
func (v *View) ModalOpen() bool {
	return v.ask || v.form.open || v.writing || v.dev.qrOpen || v.dev.pairOpen || v.dev.routeOpen
}

// SidebarCollapsed reports whether the desktop settings sidebar is currently collapsed.
func (v *View) SidebarCollapsed() bool { return v.sidebarCollapsed }

// ToggleSidebar collapses or expands the desktop settings navigation pane.
func (v *View) ToggleSidebar() {
	if !v.narrow {
		v.sidebarCollapsed = !v.sidebarCollapsed
	}
}

func (v *View) OpenPage(page Page, detail bool, dir int) {
	v.Open()
	v.page = page
	v.detail = detail
	v.navDir = dir
	if dir != 0 {
		v.navSeq++
	}
	if detail || pages[page].section != "" || page == Devices {
		v.loadPage()
	}
}

func (v *View) SelectPage(page Page, dir int) {
	v.navigateTo(page, false, dir)
}

func (v *View) CloseDetail() {
	if v.detail {
		v.DetailClosed()
	}
}

func (v *View) show(page Page) {
	v.navigateTo(page, true, 0)
}

func (v *View) navigateTo(page Page, record bool, dir int) {
	if record {
		if v.Nav != nil && v.Nav.OnVisit != nil {
			v.Nav.OnVisit(page)
		} else if v.narrow && !v.detail {
			if v.historyIdx >= 0 && v.historyIdx < len(v.history) {
				v.history = v.history[:v.historyIdx+1]
			} else {
				v.history = nil
			}
			v.history = append(v.history, page)
			v.historyIdx = len(v.history) - 1
		} else {
			if len(v.history) == 0 || v.historyIdx < 0 || v.historyIdx >= len(v.history) {
				v.history = []Page{v.page}
				v.historyIdx = 0
			}
			if v.history[v.historyIdx] != page {
				v.history = append(v.history[:v.historyIdx+1], page)
				v.historyIdx = len(v.history) - 1
			}
		}
	}
	if v.page != page {
		v.navDir = dir
		v.navSeq++
	}
	if v.page != page && v.page == Voice && v.idleDirty && !v.busy {
		v.flushIdle(true)
	}
	if v.page != page && v.page == Devices {
		v.cancelDeviceWork()
		v.closeDeviceModals()
		v.dev.selectedKind = ""
		v.dev.selectedID = ""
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

func (v *View) canGoBack() bool {
	if v.ask || v.form.open || v.dev.qrOpen || v.dev.pairOpen || v.dev.routeOpen || (v.page == Devices && v.dev.selectedKind != "") {
		return true
	}
	if v.Nav != nil && v.Nav.CanBack != nil {
		return v.Nav.CanBack()
	}
	return true
}

func (v *View) canGoForward() bool {
	if v.ask || v.form.open || v.dev.qrOpen || v.dev.pairOpen || v.dev.routeOpen {
		return false
	}
	if v.Nav != nil && v.Nav.CanForward != nil {
		return v.Nav.CanForward()
	}
	if v.narrow && !v.detail {
		return v.historyIdx == -1 && len(v.history) > 0
	}
	return v.historyIdx >= 0 && v.historyIdx+1 < len(v.history)
}

func (v *View) goBack(exit func()) {
	if v.ask {
		v.ask = false
		v.action = nil
		return
	}
	if v.dev.qrOpen || v.dev.pairOpen || v.dev.routeOpen {
		if v.dev.pairBusy || v.dev.routeBusy {
			return
		}
		v.closeDeviceModals()
		return
	}
	if v.page == Devices && v.dev.selectedKind != "" {
		v.dev.selectedKind = ""
		v.dev.selectedID = ""
		return
	}
	if v.form.open {
		v.closeEditor()
		return
	}
	if v.page == Voice && v.idleDirty && !v.busy {
		v.flushIdle(true)
	}
	if v.Nav != nil && v.Nav.Back != nil {
		v.Nav.Back()
		return
	}
	if v.narrow {
		if v.detail {
			if v.historyIdx > 0 && v.historyIdx < len(v.history) {
				v.historyIdx--
				v.navigateTo(v.history[v.historyIdx], false, -1)
				return
			}
			if v.writing {
				return
			}
			v.historyIdx = -1
			if v.DismissDetail != nil {
				v.DismissDetail()
			} else {
				v.DetailClosed()
			}
			return
		}
		if v.writing {
			return
		}
		if !v.DeferClose {
			v.Close()
		}
		exit()
		return
	}
	if v.historyIdx > 0 && v.historyIdx < len(v.history) {
		v.historyIdx--
		v.navigateTo(v.history[v.historyIdx], false, -1)
		return
	}
	if v.writing {
		return
	}
	if !v.DeferClose {
		v.Close()
	}
	exit()
}

func (v *View) goForward() {
	if v.ask || v.form.open || !v.canGoForward() {
		return
	}
	if v.Nav != nil && v.Nav.Forward != nil {
		v.Nav.Forward()
		return
	}
	v.historyIdx++
	v.navigateTo(v.history[v.historyIdx], false, 1)
}

func (v *View) loadPage() {
	v.notice, v.problem = "", ""
	if v.page == Devices {
		v.loadDevices(false)
		return
	}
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
	if v.page == Skills {
		v.loadSkillLogos(data.Skills)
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
		if e.Code == "skill_registry_flagged_content" {
			return v.t("SkillBlocked")
		}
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
		case "skill_name_conflict", "skill_already_exists":
			return v.t("SkillExists") + " · " + e.Message
		case "invalid_skill_markdown":
			return v.t("BadSkillFile") + " · " + e.Message
		case "skill_download_failed":
			return v.t("SkillDownload") + " · " + e.Message
		case "invalid_skill_archive", "skill_file_must_be_markdown_or_zip":
			return v.t("BadSkillArchive")
		case "registry_required":
			return v.t("Unsupported")
		case "rolled_back":
			return v.t("RolledBack")
		case "credential_store_locked", "credential_store_unavailable":
			return v.t("Locked")
		case "capabilities_unknown":
			return v.t("Unknown")
		case "capability_source_unavailable":
			return v.t("DiscoveryUnavailable")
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
		case "invalid_web_search_proxy":
			return v.t("Failed") + " · " + v.t("ProxyURL")
		case "invalid_callback_url":
			return v.t("Failed") + " · " + v.t("MCPCallback")
		case "flow_expired":
			return v.t("MCPAuthFailed")
		case "login_in_progress":
			return v.t("Login") + " · " + v.t("Wait")
		}
		if v.page == Skills && e.Message != "" && (strings.HasPrefix(e.Code, "skill_") || strings.HasPrefix(e.Code, "invalid_skill_") || e.Code == "body_too_large" || e.Code == "workspace_unavailable") {
			return v.t("Failed") + " · " + e.Message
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

func (v *View) run(writing bool, work task) bool {
	if v.busy || v.store == nil || !v.gateway.Connection.Available() || (writing && v.refreshFailed) {
		return false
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
	applied := false
	v.store.SettingsWork(ctx, v.gateway.Connection, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		apply, err := work(ctx, g)
		return func() {
			if gen != v.generation {
				return
			}
			applied = true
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
				if !v.busy && v.refreshAfterEdit && !v.form.open && !v.ask && !v.idleDirty {
					v.reload()
				}
				// Always notify the host window after apply/reload even when
				// v.reload() bumped v.generation, so closed modals repaint immediately.
				v.refreshUI()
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
			if v.form.exec != nil && v.form.exec.testing {
				v.form.exec.testing = false
				if !writing && !reading {
					v.form.exec.testResult = nil
					v.form.exec.testErr = v.statusError(err)
				}
			}
			if api, ok := errors.AsType[*client.APIError](err); ok && (api.Status == 401 || api.Status == 403 && api.Code != "skill_registry_flagged_content") {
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
			if writing && v.page == Skills && !v.form.open {
				v.lists[Skills].ScrollTo(0, ui.Start)
			}
			if writing {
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
		if err == nil && applied {
			return
		}
		v.refreshUI()
	})
	return true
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
	if v.dev.qrOpen || v.dev.pairOpen || v.dev.routeOpen {
		if v.dev.pairBusy || v.dev.routeBusy {
			return true
		}
		v.closeDeviceModals()
		return true
	}
	if v.page == Devices && v.dev.selectedKind != "" {
		v.dev.selectedKind = ""
		v.dev.selectedID = ""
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
	if v.page == Devices {
		v.cancelDeviceWork()
	}
	v.closeDeviceModals()
	v.dev.selectedKind = ""
	v.dev.selectedID = ""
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
	v.flushListActions()
	v.locale = c.Locale()
	// Returning to the list on a narrow desktop releases the detail.
	// Widening makes it visible again without a menu click or a UIKit push.
	if !listOnly && !narrow {
		if len(v.history) == 0 || v.historyIdx < 0 || v.historyIdx >= len(v.history) {
			v.history = []Page{v.page}
			v.historyIdx = 0
		}
		if !v.detail && v.active && (pages[v.page].section != "" || v.page == Devices) {
			v.detail = true
			v.loadPage()
		}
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
			if v.OnExitOrigin != nil && v.returnOrigin != (ui.Point{}) {
				v.OnExitOrigin(v.returnOrigin)
			}
			if !v.DeferClose {
				v.Close()
			}
			back()
		}
	}
	exitSettings := func() {
		c.CloseToast(feedbackToast)
		if v.page == Voice && v.idleDirty && !v.busy {
			v.flushIdle(true)
		}
		if v.ModalOpen() {
			return
		}
		if !v.DeferClose {
			v.Close()
		}
		back()
	}
	stepBack := func() {
		c.CloseToast(feedbackToast)
		v.goBack(back)
	}
	stepForward := func() {
		c.CloseToast(feedbackToast)
		v.goForward()
	}
	type pageTransitionKey struct {
		page Page
		seq  uint64
	}
	wideDesktop := !listOnly && !narrow && !native
	rootRow := ui.Row(c.Key("settings-root")).Fill()
	targetOpen := float32(1)
	if wideDesktop && v.sidebarCollapsed {
		targetOpen = 0
	}
	sidebarOpen := float32(1)
	if wideDesktop {
		sidebarOpen = rootRow.AnimateTo("sidebar-open", targetOpen, navigation.SidebarSpring)
	}
	rootRow.Children(func() {
		if wideDesktop {
			if sidebarOpen > 0.002 {
				ui.Box(c.Key("settings-nav-clip")).Width(theme.LeftWidth * sidebarOpen).FillHeight().Clip().Children(func() {
					nav := v.navigation(c, stepBack, stepForward, exitSettings, false)
					if sidebarOpen < 0.998 {
						nav.Translate(-(1-sidebarOpen)*theme.LeftWidth, 0).Opacity(sidebarOpen).IgnoreInput(v.sidebarCollapsed)
					}
				})
			}
		} else if listOnly || !narrow || !v.detail {
			v.navigation(c, stepBack, stepForward, exitSettings, true)
		}
		if !listOnly && (!narrow || v.detail) {
			ui.Column(c.Key("settings-detail")).Grow(1).MinWidth(0).FillHeight().Busy(v.busy).Children(func() {
				bar := c.TitleBar()
				nativeBar := native && v.PresentDetail != nil
				top := navigation.TitleBarBand(bar)
				progressTop := top
				if nativeBar {
					progressTop = 0
				} else if narrow {
					if bar.Height > 0 {
						leftPad := navigation.TitleBarLeftPad(c, bar)
						rightPad := max(t.Space(3), bar.Right+t.Space(2))
						ui.Row(c).FillWidth().Height(top).AlignItems(ui.Center).
							Padding(0, rightPad, 0, leftPad).Gap(t.Space(2)).DragWindow().Children(func() {
							v.titleBarNavControls(c, false, stepBack, stepForward)
							ui.Text(c, v.t(pages[v.page].label)).Bold().FontSize(t.Rem(1.05)).SingleLine().Ellipsis("…")
						})
					} else {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(t.Space(2), t.Space(3), t.Space(2)).Gap(t.Space(2)).DragWindow().Children(func() {
							v.backButton(c, stepBack)
							ui.Text(c, v.t(pages[v.page].label)).Bold().FontSize(t.Rem(1.15))
						})
					}
				} else if wideDesktop && sidebarOpen < 0.998 {
					const navControlsWidth = 30 + 8 + 30 + 2 + 30
					leftPad := navigation.TitleBarLeftPad(c, bar) + navControlsWidth + t.Space(2.5)
					rightPad := max(t.Space(4.75), bar.Right+t.Space(2))
					ui.Row(c).FillWidth().Height(top).AlignItems(ui.Center).
						Padding(0, rightPad, 0, leftPad).DragWindow().Children(func() {
						ui.Text(c, v.t(pages[v.page].label)).FontWeight(600).FontSize(t.Rem(.95)).
							TextColor(p.TextMuted).SingleLine().Ellipsis("…").
							Opacity(1-sidebarOpen).Translate(-8*sidebarOpen, 0)
					})
				} else {
					ui.Box(c).FillWidth().Height(top).DragWindow()
				}
				gutter := max(t.Space(4), width*.06)
				if narrow {
					gutter = t.Space(4)
				}
				if v.writing && !v.form.open {
					ui.Progress(c, -1).Label(v.t("Applying")).Absolute().Top(progressTop).Left(gutter).Right(gutter).Height(t.Space(.5)).IgnoreInput(true)
				}
				if v.notice != "" && !v.form.open && !v.ask {
					c.AddToast(ui.Toast{ID: feedbackToast, Title: v.notice, Timeout: 1800 * time.Millisecond})
					v.notice = ""
				}
				showRefreshWarning := v.refreshFailed && !v.form.open
				if showRefreshWarning {
					ui.Column(c).FillWidth().PaddingX(gutter).PaddingBottom(t.Space(2)).Children(func() { v.refreshWarning(c) })
				}
				underTopChrome := nativeBar && !showRefreshWarning
				contentTop := t.Space(2)
				if narrow {
					contentTop = t.Space(1)
				}
				if underTopChrome {
					safeTop, _, _, _ := c.SafeArea()
					contentTop = safeTop + t.Space(1)
				}
				renderPageBody := func() {
					if v.loaded && (v.page == Accounts || v.page == Models || v.page == Skills || v.page == Tools) {
						list := v.collection(c, gutter, contentTop)
						if underTopChrome {
							v.extendUnderTopChrome(c, list, "settings-detail-top-blur")
						}
						return
					}
					scroll := ui.Scroll(c.Key(v.page)).TrackScroll(&v.scroll[v.page]).Grow(1).MinHeight(0).FillWidth().Padding(contentTop, gutter, t.Space(12)).Children(func() {
						ui.Column(c.Key(v.page)).FillWidth().MaxWidth(890).AlignSelf(ui.Center).Gap(t.Space(5.75)).Disabled(v.refreshFailed).Children(func() {
							v.pageContent(c)
						})
					})
					if underTopChrome {
						v.extendUnderTopChrome(c, scroll, "settings-detail-top-blur")
					}
				}
				if nativeBar {
					ui.Column(c.Key(pageTransitionKey{v.page, v.navSeq})).Grow(1).MinHeight(0).FillWidth().Children(renderPageBody)
				} else {
					enterX := float32(0)
					if v.navDir > 0 {
						enterX = 18
					} else if v.navDir < 0 {
						enterX = -18
					}
					pageStage := ui.Box(c.Key("settings-page-stage")).Grow(1).MinHeight(0).FillWidth().Clip()
					if v.navSeq > 0 {
						pageStage.ChildExit(ui.Motion{X: -enterX})
					}
					pageStage.Children(func() {
						pageBox := ui.Column(c.Key(pageTransitionKey{v.page, v.navSeq})).Absolute().Top(0).Left(0).Right(0).Bottom(0)
						if v.navSeq > 0 {
							pageBox.Transition(ui.ElementTransition{
								Colors:    true,
								Animation: &navigation.NavSlide,
								Enter:     &ui.Motion{X: enterX, Opacity: 0},
								Exit:      &ui.Motion{X: -enterX, Opacity: 0},
							})
						}
						pageBox.Children(renderPageBody)
					})
				}
			})
		}
		if wideDesktop {
			bar := c.TitleBar()
			ui.Row(c.Key("settings-titlebar-nav")).Absolute().Top(0).Left(navigation.TitleBarLeftPad(c, bar)).
				Height(navigation.TitleBarBand(bar)).AlignItems(ui.Center).Children(func() {
				v.titleBarNavControls(c, true, stepBack, stepForward)
			})
		}
	})
	if listOnly {
		return
	}
	if v.form.open {
		v.editor(c)
	}
	if v.page == Devices {
		v.renderDeviceModals(c)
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
	} else if !v.ModalOpen() {
		if c.Shortcut(0, ui.KeyEscape) && !v.search.Focused(c) {
			leave()
		} else if !v.native && navigation.ShortcutBack.Pressed(c) {
			stepBack()
		} else if !v.native && navigation.ShortcutForward.Pressed(c) {
			stepForward()
		} else if !v.native && !v.narrow && navigation.ShortcutToggleSidebar.Pressed(c) {
			v.sidebarCollapsed = !v.sidebarCollapsed
		} else if !v.native && navigation.ShortcutSearch.Pressed(c) {
			if !v.narrow && v.sidebarCollapsed {
				v.sidebarCollapsed = false
				v.pendingFocusSearch = true
				c.Invalidate()
			} else {
				v.pendingFocusSearch = false
				v.search.SelectAll(c)
			}
		}
	}
}

func (v *View) backButton(c *ui.Context, back func()) {
	btn := navigation.CircleIconButton(c.Key("back"), v.palette, "chev-l", v.t("Back"))
	if btn.Clicked() {
		if pt, ok := motion.BoundsCenter(btn.LayoutBounds()); ok && v.OnExitOrigin != nil {
			v.OnExitOrigin(pt)
		}
		back()
	}
}

func (v *View) titleBarNavControls(c *ui.Context, showSidebarToggle bool, back, forward func()) {
	sidebarLabel := v.t("HideSidebar")
	if v.sidebarCollapsed {
		sidebarLabel = v.t("ShowSidebar")
	}
	navigation.TitleBarNav(c, v.palette, navigation.TitleBarControls{
		ShowSidebarToggle: showSidebarToggle,
		SidebarCollapsed:  v.sidebarCollapsed,
		SidebarLabel:      sidebarLabel,
		OnToggleSidebar:   func() { v.sidebarCollapsed = !v.sidebarCollapsed },
		BackLabel:         v.t("Back"),
		BackDisabled:      !v.canGoBack(),
		OnBack:            back,
		ForwardLabel:      v.t("Forward"),
		ForwardDisabled:   !v.canGoForward(),
		OnForward:         forward,
	})
}

func (v *View) extendUnderTopChrome(c *ui.Context, scroll ui.Element, key string) {
	safeTop, _, covered, _ := c.SafeArea()
	if !v.native || safeTop <= 0 {
		return
	}
	t := c.Theme()
	scroll.MarginTop(-safeTop)
	_, h := c.Size()
	if covered > 120 {
		h -= covered
	}
	end := min(.45, (safeTop+t.Space(2))/max(1, h))
	scroll.MaskLinearGradient(ui.LinearGradient{
		Angle: 180,
		From:  ui.RGBA(0, 0, 0, .10),
		To:    ui.RGB(0, 0, 0),
		Start: end * .62,
		End:   end,
	})
	ui.Box(c.Key(key)).Absolute().Left(0).Right(0).Top(-safeTop).Height(safeTop + t.Space(2)).
		PassThrough().Material(glass.Blur{
		Radius: 9,
		Mask: &ui.LinearGradient{
			Angle: 0,
			From:  ui.Transparent,
			To:    ui.RGB(0, 0, 0),
			End:   .65,
		},
	})
}

func (v *View) Sync(state store.SettingsState) {
	prev := v.gateway
	v.gateway = state
	changed := prev.Connection != state.Connection
	sameGateway := prev.Connection.ID != "" && prev.Connection.ID == state.Connection.ID
	switchedGateway := changed && !sameGateway
	// The device info may predate the last HTTP response. Do not let an
	// unrelated chat notification reapply an older permission grant.
	newScopes := state.PermissionsKnown && (!prev.PermissionsKnown || prev.CanRead != state.CanRead || prev.CanManage != state.CanManage)
	permissionsChanged := newScopes && v.permissionsKnown && (v.canRead != state.CanRead || v.canManage != state.CanManage)
	expectedDevTransition := v.dev.pairBusy || v.dev.signingOutID != "" || v.dev.reconnectingLocal
	if permissionsChanged {
		v.clearSession()
		v.notice, v.problem = "", ""
	} else if switchedGateway {
		if expectedDevTransition {
			v.clearNonDeviceSession()
			v.resetDevicesData()
		} else {
			v.clearSession()
			v.notice, v.problem = "", ""
		}
	} else if sameGateway && changed {
		// Same Gateway reconnected or switched route: drop non-device page
		// state bound to the old connection, but keep Devices drill-down,
		// open modals, and in-flight device action generation intact.
		v.recent = nil
		v.resetRemote()
		if v.page != Devices {
			v.notice, v.problem = "", ""
		}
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
		if v.active && (!v.narrow || v.detail) {
			if v.page == Devices {
				if state.Connection.Available() && !expectedDevTransition {
					v.loadDevices(v.consumeProbeNextLoad())
				}
			} else if pages[v.page].section != "" {
				v.refreshAfterEdit = true
				if !v.busy && !v.form.open && !v.ask && !v.idleDirty {
					v.reload()
				}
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
	case Devices:
		v.devicesPage(c)
	case Accounts:
		v.accounts(c)
	case Models:
		v.models(c)
	case Tools:
		v.tools(c)
	case Skills:
		v.skills(c)
	case Voice:
		v.voice(c)
	case About:
		v.about(c)
	}
}
