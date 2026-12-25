package settings

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestSettingsPopulatedLayouts(t *testing.T) {
	for _, tc := range []struct {
		width, height int
		locale        string
		dark          bool
	}{
		{1024, 939, "zh-Hans", false}, {1160, 760, "en", true},
		{760, 530, "zh-Hans", true}, {375, 812, "zh-Hans", false}, {320, 640, "en", true},
	} {
		t.Run(fmt.Sprintf("%dx%d-%s", tc.width, tc.height, tc.locale), func(t *testing.T) {
			v, tt := fixtureView(tc.width, tc.height, tc.dark)
			tt.SetLocale(tc.locale)
			v.detail, v.loaded, v.idle = true, true, "300"
			v.data = fixtureData()
			for _, provider := range []struct{ name, base string }{
				{"OpenAI", "https://api.openai.com/v1"},
				{"Anthropic", "https://api.anthropic.com/v1"},
				{"DeepSeek", "https://api.deepseek.com/v1"},
				{"OpenRouter", "https://openrouter.ai/api/v1"},
				{"Gemini", "https://generativelanguage.googleapis.com/v1beta"},
				{"Ollama", "http://localhost:11434/v1"},
				{"Moonshot", "https://api.moonshot.cn/v1"},
				{"通义千问", "https://dashscope.aliyuncs.com/compatible-mode/v1"},
			} {
				a := protocol.AccountView{Configured: true, ModelCount: 1, EnabledCount: 1, CanFetch: true}
				a.Name, a.ID, a.APIBase = provider.name, provider.name, provider.base
				v.data.Accounts = append(v.data.Accounts, a)
				m := protocol.ModelView{ProviderName: a.Name, Eligible: []string{"chat"}}
				m.ID, m.ProviderID, m.Enabled = a.ID+"-test", a.ID, true
				m.Name, m.UpstreamID = "Example", "example/"+strings.Repeat("abcdefgh", 6)
				v.data.Models = append(v.data.Models, m)
			}
			v.data.Default = v.data.Models[0].ID
			v.data.Tools = []client.BuiltinTool{
				{Name: "read_file", Description: "Read file content from the workspace.", Category: "filesystem", Status: "enabled"},
				{Name: "exec", Description: "Run shell commands inside the workspace sandbox.", Category: "filesystem", Status: "enabled"},
				{Name: "web_search", Description: "Search the web using configured providers.", Category: "web", Status: "enabled"},
				{Name: "spawn", Description: "Launch background subagents.", Category: "agents", Status: "blocked", ReasonCode: "requires_subagent"},
			}
			v.data.MCP.Enabled = true
			v.data.MCP.Servers = []client.MCPServer{{Name: "test-server-with-a-long-identifier", Transport: "stdio", Status: "idle", Enabled: true}, {Name: "Example", Transport: "streamable-http", Status: "disabled"}}
			v.data.Skills = []client.Skill{
				{ID: "1", Name: "a-long-name-for-an-installed-skill", Description: "Sample text to check wrapping on small displays.", Source: "workspace", CanDelete: true},
				{ID: "2", Name: "weather", Source: "builtin", Enabled: true},
				{ID: "3", Name: "github", Source: "plugin", Description: "Description", Enabled: true},
			}
			for _, page := range []Page{Accounts, Models, Tools, Skills, Voice} {
				v.page = page
				tt.Frame()
				tt.Advance(300 * time.Millisecond)
				for _, node := range tt.AccessAll() {
					b := node.Bounds
					if node.Focusable && b.W > 0 && b.H > 0 && (b.X < -1 || b.X+b.W > float32(tc.width)+1) {
						t.Errorf("clipped %v on %s: %+v", node.Name, pages[page].label, b)
					}
				}
				saveView(t, tt, fmt.Sprintf("populated-%d-%s", tc.width, pages[page].label))
			}
		})
	}
}

func TestSettingsProviderDisclosureAndFiltering(t *testing.T) {
	v, tt := fixtureView(1024, 939, false)
	v.page, v.detail, v.loaded = Accounts, true, true
	v.data = fixtureData()
	a := protocol.AccountView{Configured: true, ModelCount: 1, CanFetch: true}
	a.Name, a.ID, a.APIBase = "Provider", "provider", "https://api.openai.com/v1"
	second := a
	second.Name, second.ID = "Second", "second"
	v.data.Accounts = []protocol.AccountView{a, second}
	m := protocol.ModelView{}
	m.Metadata.Limits.Context = 128000
	m.Metadata.Limits.Output = 8192
	m.Metadata.Input = []string{"text", "image", "pdf"}
	m.Metadata.Output = []string{"text"}
	m.Name, m.UpstreamID, m.ID, m.ProviderID = "Example", "vendor/model", "example", a.ID
	m.Parameters = []string{"temperature", "request_timeout"}
	other := m
	other.ProviderID, other.ID, other.Name = second.ID, "other", "Second model"
	v.data.Models = []protocol.ModelView{m, other}
	tt.Frame()
	if tt.HasText(other.Name) {
		t.Fatal("every provider was expanded")
	}
	if !tt.HasText(m.Name) {
		t.Fatal("provider list did not open")
	}
	if err := tt.Click(a.Name); err != nil {
		t.Fatal(err)
	}
	tt.Advance(320 * time.Millisecond)
	if node, ok := tt.AccessByRole(ui.RoleDisclosure, a.Name); !ok || node.Expanded || tt.HasText(m.Name) {
		t.Fatalf("collapse failed: %+v, %v", node, tt.Texts())
	}
	v.filter = "VENDOR"
	tt.Frame()
	tt.Advance(320 * time.Millisecond)
	if !tt.HasText(m.Name) || !tt.HasText(other.Name) {
		t.Fatal("filter did not reveal all matching accounts")
	}
	if err := tt.Click(v.t("Manage") + " " + m.Name); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("128000") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click(v.t("Capabilities")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(v.t("ModelIO")) {
		t.Fatal("model details did not expand")
	}
	if !tt.HasText(v.t("ModePDF")) {
		t.Fatalf("model metadata not shown: %v", tt.Texts())
	}
	saveView(t, tt, "model-details")
	if err := tt.Click(v.t("Params")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(v.t("Temperature")) || tt.HasText(v.t("Timeout")) {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click(v.t("Advanced")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(v.t("Timeout")) || !tt.HasText(v.t("Temperature")) {
		t.Fatal(tt.Texts())
	}
	saveView(t, tt, "model-advanced")
}

func TestSettingsAudioModelActions(t *testing.T) {
	v, tt := fixtureView(1024, 939, false)
	v.page, v.detail, v.loaded, v.idle = Voice, true, true, "300"
	v.data = fixtureData()
	tt.Frame()
	if err := tt.Click(v.t("More")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	saveView(t, tt, "voice-actions")
	if err := tt.Click(v.t("Delete")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !v.ask || v.writing {
		t.Fatal("deletion must wait for confirmation")
	}
	v.Back()
	m := &v.data.Audio.AudioModel
	m.Installed, m.Status = false, "not_installed"
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click(v.t("Download")); err != nil {
		t.Fatal(err)
	}
	if !v.ask || v.writing {
		t.Fatal("download must wait for confirmation")
	}
	v.Back()
	m.Status, m.Progress = "downloading", .4
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if _, ok := tt.AccessByRole(ui.RoleButton, v.t("Cancel")); !ok {
		t.Fatal("download cancellation missing")
	}
	saveView(t, tt, "voice-downloading")
}

func TestSettingsSearchShortcutRespectsTextInput(t *testing.T) {
	v, tt := fixtureView(1024, 939, false)
	v.page, v.detail, v.loaded = Accounts, true, true
	v.data = fixtureData()
	tt.Frame()
	if err := tt.Click(v.t("FilterModels")); err != nil {
		t.Fatal(err)
	}
	tt.Type("vendor")
	tt.Key(0, ui.KeySlash)
	tt.Type("/item")
	tt.Frame()
	if !strings.Contains(v.filter, "/item") || v.query != "" {
		t.Fatalf("search stole the provider filter input: %q / %q", v.query, v.filter)
	}
	tt.ClickAt(990, 300)
	tt.Key(0, ui.KeySlash)
	tt.Type("MCP")
	tt.Frame()
	if v.query != "MCP" || tt.HasText(v.t("General")) || !tt.HasText(v.t("ToolsPage")) {
		t.Fatalf("shortcut didn't filter settings: %q, %v", v.query, tt.Texts())
	}
}

func TestSettingsDesktopTitleBar(t *testing.T) {
	for _, width := range []int{760, 1024} {
		v, tt := fixtureView(width, 530, false)
		bar := ui.TitleBar{Height: 40, Left: 70, Bottom: 28}
		tt.SetTitleBar(bar)
		tt.Frame()
		if slices.Contains(tt.Texts(), "PicoBot") {
			t.Errorf("removed brand header still rendered at %d", width)
		}
		back, ok := tt.AccessByRole(ui.RoleButton, v.t("Back"))
		if !ok || back.Bounds.X < bar.Left || back.Bounds.Y < 0 || back.Bounds.Y+back.Bounds.H > bar.Height {
			t.Errorf("back button not aligned in title bar at %d: %+v", width, back.Bounds)
		}
		fwd, ok := tt.AccessByRole(ui.RoleButton, v.t("Forward"))
		if !ok || fwd.Bounds.X < back.Bounds.X+back.Bounds.W || fwd.Bounds.Y < 0 || fwd.Bounds.Y+fwd.Bounds.H > bar.Height {
			t.Errorf("forward button not aligned in title bar at %d: %+v", width, fwd.Bounds)
		}
		if width >= 1024 {
			toggle, ok := tt.AccessByRole(ui.RoleButton, v.t("HideSidebar"))
			if !ok || toggle.Bounds.X < bar.Left || toggle.Bounds.Y < 0 || toggle.Bounds.Y+toggle.Bounds.H > bar.Height {
				t.Errorf("sidebar toggle not aligned in title bar: %+v", toggle.Bounds)
			}
			if err := tt.Click(v.t("HideSidebar")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.FramePending() {
				t.Fatal("sidebar collapse should animate")
			}
			tt.Advance(90 * time.Millisecond)
			if midToggle, ok := tt.AccessByRole(ui.RoleButton, v.t("ShowSidebar")); !ok || midToggle.Bounds != toggle.Bounds {
				t.Fatalf("sidebar toggle moved mid-animation: before=%+v mid=%+v", toggle.Bounds, midToggle.Bounds)
			}
			tt.Advance(450 * time.Millisecond)
			if tt.FramePending() {
				t.Fatal("sidebar collapse animation did not settle")
			}
			if tt.HasText(v.t("Search")) {
				t.Fatal("sidebar search still visible when collapsed")
			}
			collapsedToggle, ok := tt.AccessByRole(ui.RoleButton, v.t("ShowSidebar"))
			if !ok || collapsedToggle.Bounds != toggle.Bounds {
				t.Fatalf("sidebar toggle moved on collapse: before=%+v after=%+v", toggle.Bounds, collapsedToggle.Bounds)
			}
			collapsedBack, ok := tt.AccessByRole(ui.RoleButton, v.t("Back"))
			if !ok || collapsedBack.Bounds != back.Bounds {
				t.Fatalf("back button moved on collapse: before=%+v after=%+v", back.Bounds, collapsedBack.Bounds)
			}
			saveView(t, tt, "desktop-sidebar-collapsed")
			if err := tt.Click(v.t("ShowSidebar")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Advance(500 * time.Millisecond)
			if tt.FramePending() || !tt.HasText(v.t("Search")) {
				t.Fatal("sidebar did not expand and settle")
			}
		}
		ret, ok := tt.AccessByRole(ui.RoleButton, v.t("ReturnHome"))
		if !ok || ret.Bounds.H < 39 || ret.Bounds.Y+ret.Bounds.H > 531 {
			t.Errorf("return home button out of bottom-left bounds at %d x 530: ret=%+v", width, ret.Bounds)
		} else if width >= 1024 && ret.Bounds.X+ret.Bounds.W > 248 {
			t.Errorf("return home button overflows desktop sidebar at %d: %+v", width, ret.Bounds)
		}
		about, ok := tt.AccessByRole(ui.RoleButton, v.t("About"))
		if !ok {
			t.Fatalf("missing info About button at %d x 530", width)
		}
		if width < 1024 {
			if about.Bounds.Y < 0 || about.Bounds.Y+about.Bounds.H > bar.Height || about.Bounds.X < float32(width)/2 {
				t.Errorf("narrow info About button not aligned at top-right title bar: %+v", about.Bounds)
			}
		} else {
			if about.Bounds.X < ret.Bounds.X+ret.Bounds.W || about.Bounds.X+about.Bounds.W > 248 || about.Bounds.Y+about.Bounds.H > 531 {
				t.Errorf("desktop info About button not aligned beside ReturnHome in footer: about=%+v ret=%+v", about.Bounds, ret.Bounds)
			}
		}
		if last, ok := tt.AccessByRole(ui.RoleButton, v.t("Chat")); !ok || last.Bounds.H < 33 || last.Bounds.Y+last.Bounds.H > ret.Bounds.Y {
			t.Errorf("last menu item needs a scroll at %d x 530: last=%+v ret=%+v", width, last.Bounds, ret.Bounds)
		}
		saveView(t, tt, fmt.Sprintf("short-desktop-%d", width))
		if width == 760 {
			if err := tt.Click(v.t("General")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			detailBack, ok := tt.AccessByRole(ui.RoleButton, v.t("Back"))
			if !ok || detailBack.Bounds.X < bar.Left || detailBack.Bounds.Y < 0 || detailBack.Bounds.Y+detailBack.Bounds.H > bar.Height {
				t.Errorf("detail back button not aligned in title bar: %+v", detailBack.Bounds)
			}
			saveView(t, tt, "min-desktop-detail")
			continue
		}
		tt.SetSize(width, 470)
		tt.Frame()
		tt.Scroll(100, 300, 0, 140)
		tt.Advance(320 * time.Millisecond)
		ret, ok = tt.AccessByRole(ui.RoleButton, v.t("ReturnHome"))
		if !ok || ret.Bounds.Y+ret.Bounds.H > 471 || ret.Bounds.H < 39 {
			t.Fatalf("return home button clipped at 470px height: %+v", ret.Bounds)
		}
		about, ok = tt.AccessByRole(ui.RoleButton, v.t("About"))
		if !ok || about.Bounds.Y+about.Bounds.H > 471 || about.Bounds.X+about.Bounds.W > 248 {
			t.Fatalf("info About button clipped at 470px height: %+v", about.Bounds)
		}
		last, ok := tt.AccessByRole(ui.RoleButton, v.t("Chat"))
		if !ok || last.Bounds.Y+last.Bounds.H > ret.Bounds.Y || last.Bounds.H < 33 {
			t.Fatalf("last setting is clipped after scrolling: last=%+v ret=%+v", last.Bounds, ret.Bounds)
		}
		tt.Move(last.Bounds.X+5, last.Bounds.Y+last.Bounds.H/2)
		tt.Advance(280 * time.Millisecond)
		saveView(t, tt, "short-desktop-hover")
		tt.ClickAt(last.Bounds.X+9, last.Bounds.Y+last.Bounds.H/2)
		tt.Frame()
		if v.page != Chat || !tt.HasText(v.t("Stream")) {
			t.Fatal("cannot reach Chat after scrolling")
		}
		if err := tt.Click(v.t("About")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if v.page != About || !tt.HasText(v.t("Version")) {
			t.Fatal("cannot reach About from footer info button")
		}
		v.query = "MCP"
		tt.Frame()
		tt.Advance(260 * time.Millisecond)
		search, ok := tt.Find(v.t("Search"))
		if !ok {
			t.Fatal("missing search field")
		}
		if entry, ok := tt.AccessByRole(ui.RoleButton, v.t("ToolsPage")); !ok || entry.Bounds.H < 33 || entry.Bounds.Y < search.Y+search.H {
			t.Fatalf("filtered result lost under the search box: entry=%+v search=%+v", entry.Bounds, search)
		}
	}
}

func TestSettingsLayeredNavigationAndInfoButton(t *testing.T) {
	// Mobile spacious layout: layered inset cards, summaries, quick add device, and top-right info button.
	v, tt := fixtureView(390, 844, true)
	tt.Frame()
	saveView(t, tt, "mobile-layered-dark-offline")

	back, ok := tt.AccessByRole(ui.RoleButton, v.t("Back"))
	if !ok {
		t.Fatal("missing mobile top-left close button")
	}
	about, ok := tt.AccessByRole(ui.RoleButton, v.t("About"))
	if !ok {
		t.Fatal("missing mobile top-right info button")
	}
	if about.Bounds.X <= back.Bounds.X+back.Bounds.W || about.Bounds.Y != back.Bounds.Y {
		t.Fatalf("mobile header buttons not aligned symmetrically: back=%+v about=%+v", back.Bounds, about.Bounds)
	}
	if !tt.HasText(v.t("Disconnected")) || !tt.HasText(v.t("AddDevice")) || !tt.HasText(v.t("DevicesOfflineCaption")) {
		t.Fatalf("missing mobile connection summary/add/caption: %v", tt.Texts())
	}
	if !tt.HasText(v.t("AccountsSubtitle")) || !tt.HasText(v.t("ModelsSubtitle")) || !tt.HasText(v.t("ToolsSubtitle")) {
		t.Fatalf("missing mobile highlight subtitles: %v", tt.Texts())
	}
	if !tt.HasText(v.t("System")) {
		t.Fatalf("missing General appearance summary: %v", tt.Texts())
	}

	// Voice mode summary reflects current voice mode.
	v.gateway.GatewayName = "Studio Mac"
	v.gateway.Connected = true
	v.voiceMode = "local"
	tt.Frame()
	if !tt.HasText(v.t("Local")) {
		t.Fatalf("missing Voice mode summary: %v", tt.Texts())
	}

	// Clicking info button navigates to About; searching "版本" also surfaces About.
	if err := tt.Click(v.t("About")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !v.detail || v.page != About || !tt.HasText(v.t("Version")) {
		t.Fatalf("info button did not open About: detail=%v page=%v", v.detail, v.page)
	}
	if err := tt.Click(v.t("Back")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	v.query = v.t("Version")
	tt.Frame()
	if !tt.HasText(v.t("About")) {
		t.Fatalf("searching Version did not surface About in results: %v", tt.Texts())
	}

	// Desktop wide layout: grouped sidebar with section headers and footer info button.
	dv, dtt := fixtureView(1160, 760, true)
	dtt.Frame()
	saveView(t, dtt, "desktop-layered-dark")
	for _, groupKey := range []string{"GroupConnection", "GroupModels", "GroupCapabilities", "GroupPreferences"} {
		if !dtt.HasText(dv.t(groupKey)) {
			t.Fatalf("missing desktop sidebar group header %s: %v", groupKey, dtt.Texts())
		}
	}
	dAbout, ok := dtt.AccessByRole(ui.RoleButton, dv.t("About"))
	if !ok {
		t.Fatal("missing desktop footer info button")
	}
	if dAbout.Bounds.X+dAbout.Bounds.W > 248 {
		t.Fatalf("desktop footer info button overflows sidebar: %+v", dAbout.Bounds)
	}
}

func TestSettingsNativeTransparentHeader(t *testing.T) {
	v := New(nil, nil)
	v.Open()
	v.PresentDetail = func() {}
	v.DismissDetail = v.DetailClosed
	const safeTop = 98
	list := ui.NewTester(func(c *ui.Context) {
		th, p := theme.Build(false)
		ui.Themed(c, th).Fill().Children(func() { v.RenderNativeList(c, p, func() {}) })
	}, 390, 844)
	list.SetLocale("zh-Hans")
	list.SetInsets(safeTop, 0, 34, 0)
	list.Frame()
	if slices.Contains(list.Texts(), "PicoBot") {
		t.Fatal("native iOS settings list still renders brand header")
	}
	if _, ok := list.AccessByRole(ui.RoleButton, v.t("Back")); ok {
		t.Fatal("native iOS settings list must not render duplicate back button")
	}
	if _, ok := list.AccessByRole(ui.RoleButton, v.t("ReturnHome")); ok {
		t.Fatal("native iOS settings list must not render desktop return home button")
	}
	search, ok := list.Find(v.t("Search"))
	if !ok {
		t.Fatal("missing search field on native iOS settings list")
	}
	if search.Y < safeTop || search.Y > safeTop+16 {
		t.Fatalf("search field not anchored right below transparent nav bar: %+v", search)
	}
	saveView(t, list, "ios-settings-list")

	// Scrolling moves content smoothly behind the transparent iOS navigation bar.
	list.SetSize(390, 420)
	list.Frame()
	list.Scroll(195, 300, 0, 120)
	list.Advance(320 * time.Millisecond)
	scrolledSearch, ok := list.Find(v.t("Search"))
	if !ok || scrolledSearch.Y >= safeTop {
		t.Fatalf("native iOS settings list did not scroll under transparent nav bar: before=%+v after=%+v", search, scrolledSearch)
	}

	v.page, v.detail, v.loaded = General, true, true
	detail := ui.NewTester(func(c *ui.Context) {
		th, p := theme.Build(false)
		ui.Themed(c, th).Fill().Children(func() { v.Render(c, p, true, true, func() {}) })
	}, 390, 844)
	detail.SetLocale("zh-Hans")
	detail.SetInsets(safeTop, 0, 34, 0)
	detail.Frame()
	appearance, ok := detail.Find(v.t("Appearance"))
	if !ok {
		t.Fatal("missing appearance card on native iOS detail")
	}
	if appearance.Y < safeTop || appearance.Y > safeTop+48 {
		t.Fatalf("detail content pushed too far below transparent nav bar: %+v", appearance)
	}
	saveView(t, detail, "ios-settings-detail")
	detail.SetSize(390, 500)
	detail.Frame()
	detail.Scroll(195, 360, 0, 120)
	detail.Advance(320 * time.Millisecond)
	scrolledAppearance, ok := detail.Find(v.t("Appearance"))
	if !ok || scrolledAppearance.Y >= safeTop {
		t.Fatalf("native iOS settings detail did not scroll under transparent nav bar: before=%+v after=%+v", appearance, scrolledAppearance)
	}
	saveView(t, detail, "ios-settings-detail-scrolled")
}

func TestSettingsHistoryNavigation(t *testing.T) {
	exited := 0
	v := New(nil, nil)
	v.Open()
	tt := ui.NewTester(func(c *ui.Context) {
		w, _ := c.Size()
		t, p := theme.BuildAccent(false, v.Prefs.Value.Accent)
		ui.Themed(c, t).Fill().Children(func() { v.Render(c, p, w < theme.NarrowWidth, false, func() { exited++ }) })
	}, 1024, 720)
	tt.SetLocale("zh-Hans")
	tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 70, Bottom: 28})
	tt.Frame()

	fwd, ok := tt.AccessByRole(ui.RoleButton, v.t("Forward"))
	if !ok || !fwd.Disabled {
		t.Fatalf("forward should start disabled: %+v", fwd)
	}
	for _, label := range []string{v.t("Chat"), v.t("About")} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if v.page != About {
		t.Fatalf("expected About, got %v", v.page)
	}

	// Step back twice: About -> Chat -> General.
	if err := tt.Click(v.t("Back")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if v.page != Chat || exited != 0 {
		t.Fatalf("first back: page=%v exited=%d", v.page, exited)
	}
	if fwd, ok := tt.AccessByRole(ui.RoleButton, v.t("Forward")); !ok || fwd.Disabled {
		t.Fatalf("forward should be enabled after back: %+v", fwd)
	}
	tt.Key(ui.Cmd, ui.KeyBracketLeft)
	tt.Frame()
	if v.page != General || exited != 0 {
		t.Fatalf("Cmd+[ back: page=%v exited=%d", v.page, exited)
	}

	// Step forward via shortcut and button: General -> Chat -> About.
	tt.Key(ui.Cmd, ui.KeyBracketRight)
	tt.Frame()
	if v.page != Chat {
		t.Fatalf("Cmd+] forward: page=%v", v.page)
	}
	if err := tt.Click(v.t("Forward")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if v.page != About {
		t.Fatalf("button forward: page=%v", v.page)
	}
	if fwd, ok := tt.AccessByRole(ui.RoleButton, v.t("Forward")); !ok || !fwd.Disabled {
		t.Fatalf("forward should disable at end of history: %+v", fwd)
	}

	// Navigating after going back truncates forward history.
	if err := tt.Click(v.t("Back")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(v.t("Voice")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if v.page != Voice {
		t.Fatalf("expected Voice, got %v", v.page)
	}
	if fwd, ok := tt.AccessByRole(ui.RoleButton, v.t("Forward")); !ok || !fwd.Disabled {
		t.Fatalf("forward history was not truncated: %+v", fwd)
	}

	// Cmd+B toggles sidebar collapse with animation and settles cleanly.
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	if !v.sidebarCollapsed || !tt.FramePending() {
		t.Fatal("Cmd+B did not start sidebar collapse animation")
	}
	tt.Advance(500 * time.Millisecond)
	if tt.FramePending() || tt.HasText(v.t("Search")) {
		t.Fatal("Cmd+B did not finish collapsing sidebar")
	}
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if v.sidebarCollapsed || tt.FramePending() || !tt.HasText(v.t("Search")) {
		t.Fatal("Cmd+B did not expand sidebar")
	}

	// Back through remaining history (Voice -> Chat -> General -> exit).
	for _, want := range []Page{Chat, General} {
		if err := tt.Click(v.t("Back")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if v.page != want || exited != 0 {
			t.Fatalf("back expected %v (exited=0), got %v (exited=%d)", want, v.page, exited)
		}
	}
	if err := tt.Click(v.t("Back")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if exited != 1 {
		t.Fatalf("back at start of history should exit settings, got exited=%d", exited)
	}

	// Narrow desktop supports list <-> detail back & forward.
	v.Open()
	exited = 0
	tt.SetSize(760, 530)
	tt.Frame()
	if fwd, ok := tt.AccessByRole(ui.RoleButton, v.t("Forward")); !ok || !fwd.Disabled {
		t.Fatalf("narrow forward should start disabled: %+v", fwd)
	}
	if err := tt.Click(v.t("Chat")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !v.detail || v.page != Chat {
		t.Fatalf("narrow detail did not open: detail=%v page=%v", v.detail, v.page)
	}
	if err := tt.Click(v.t("Back")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if v.detail || exited != 0 {
		t.Fatalf("narrow back should return to list: detail=%v exited=%d", v.detail, exited)
	}
	if err := tt.Click(v.t("Forward")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !v.detail || v.page != Chat {
		t.Fatalf("narrow forward should reopen detail: detail=%v page=%v", v.detail, v.page)
	}

	// Bottom-left ReturnHome button exits settings in one click regardless of page depth,
	// and is disabled while a write is in flight.
	v.Open()
	exited = 0
	tt.SetSize(1024, 720)
	tt.Frame()
	for _, label := range []string{v.t("Chat"), v.t("About")} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	v.writing = true
	tt.Frame()
	if ret, ok := tt.AccessByRole(ui.RoleButton, v.t("ReturnHome")); !ok || !ret.Disabled {
		t.Fatalf("return home button should be disabled while writing: %+v", ret)
	}
	v.writing = false
	tt.Frame()
	if err := tt.Click(v.t("ReturnHome")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if exited != 1 || v.active {
		t.Fatalf("return home did not exit settings directly: exited=%d active=%v", exited, v.active)
	}
}

func TestToolDetailsUseGatewayParameters(t *testing.T) {
	v, tt := fixtureView(375, 812, false)
	v.page, v.toolsTab, v.detail, v.loaded = Tools, 1, true, true
	v.data = fixtureData()
	if err := json.Unmarshal([]byte(`{"enabled":true,"servers":[{"name":"laboratory","transport":"streamable-http","status":"connected","configured_enabled":true,"tools":[
		{"name":"echo","description":"Echo a message","parameters":[{"name":"message","type":"string","required":true,"description":"Text to echo"},{"name":"times","type":"integer","required":false}]},
		{"name":"list","parameters":[{"name":"offset","type":"integer","required":false}]},
		{"name":"ping","parameters":[]}
	]}]}`), &v.data.MCP); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
	}
	click(v.t("ServerTools"))
	for _, label := range []string{"message", "string", "Text to echo", "必填", "选填"} {
		if !tt.HasText(label) {
			t.Fatalf("missing %s in %v", label, tt.Texts())
		}
	}
	if strings.Contains(strings.Join(tt.Texts(), ""), `"required":`) || tt.HasText("offset") {
		t.Fatal("raw or collapsed parameters are visible")
	}
	saveView(t, tt, "mcp-arguments")
	click("list")
	if !tt.HasText("offset") || slices.Contains(tt.Texts(), "message") {
		t.Fatal(tt.Texts())
	}
	click(v.t("FilterTools"))
	tt.Type("TEXT TO ECHO")
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	if !tt.HasText("echo") || !slices.Contains(tt.Texts(), "message") || tt.HasText("list") {
		t.Fatal(tt.Texts())
	}
	saveView(t, tt, "mcp-argument-search")
}
