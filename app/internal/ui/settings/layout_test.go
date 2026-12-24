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
			v.data.MCP.Enabled = true
			v.data.MCP.Servers = []client.MCPServer{{Name: "test-server-with-a-long-identifier", Transport: "stdio", Status: "idle", Enabled: true}, {Name: "Example", Transport: "streamable-http", Status: "disabled"}}
			v.data.Skills = []client.Skill{
				{ID: "1", Name: "a-long-name-for-an-installed-skill", Description: "Sample text to check wrapping on small displays.", Source: "workspace", CanDelete: true},
				{ID: "2", Name: "weather", Source: "builtin", Enabled: true},
				{ID: "3", Name: "github", Source: "plugin", Description: "Description", Enabled: true},
			}
			for _, page := range []Page{Accounts, Models, MCP, Skills, Voice} {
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
	if !tt.HasText(v.t("Purposes")) {
		t.Fatal("model details did not expand")
	}
	saveView(t, tt, "model-details")
	if err := tt.Click(v.t("Params")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(220 * time.Millisecond)
	if !tt.HasText(v.t("Temperature")) || tt.HasText(v.t("Timeout")) {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click(v.t("Advanced")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(v.t("Timeout")) || tt.HasText(v.t("Temperature")) {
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
	if v.query != "MCP" || tt.HasText(v.t("General")) || !tt.HasText(v.t("MCP")) {
		t.Fatalf("shortcut didn't filter settings: %q, %v", v.query, tt.Texts())
	}
}

func TestSettingsDesktopTitleBar(t *testing.T) {
	for _, width := range []int{760, 1024} {
		v, tt := fixtureView(width, 530, false)
		bar := ui.TitleBar{Height: 40, Left: 70, Bottom: 28}
		tt.SetTitleBar(bar)
		tt.Frame()
		if back, ok := tt.AccessByRole(ui.RoleButton, v.t("Back")); !ok || back.Bounds.Y < bar.Bottom+8 {
			t.Errorf("window controls crowd the brand at %d: %+v", width, back.Bounds)
		}
		if last, ok := tt.AccessByRole(ui.RoleButton, v.t("About")); !ok || last.Bounds.H < 43 || last.Bounds.Y+last.Bounds.H > 531 {
			t.Errorf("last menu item needs a scroll at %d x 530: %+v", width, last.Bounds)
		}
		saveView(t, tt, fmt.Sprintf("short-desktop-%d", width))
		if width == 760 {
			if err := tt.Click(v.t("General")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if back, ok := tt.AccessByRole(ui.RoleButton, v.t("Back")); !ok || back.Bounds.Y < bar.Bottom+8 {
				t.Errorf("detail back button overlaps window controls: %+v", back.Bounds)
			}
			saveView(t, tt, "min-desktop-detail")
			continue
		}
		tt.SetSize(width, 470)
		tt.Frame()
		tt.Scroll(100, 420, 0, 110)
		tt.Advance(320 * time.Millisecond)
		last, ok := tt.AccessByRole(ui.RoleButton, v.t("About"))
		if !ok || last.Bounds.Y+last.Bounds.H > 471 || last.Bounds.H < 43 {
			t.Fatalf("last setting is clipped after scrolling: %+v", last.Bounds)
		}
		tt.Move(last.Bounds.X+5, last.Bounds.Y+last.Bounds.H/2)
		tt.Advance(280 * time.Millisecond)
		saveView(t, tt, "short-desktop-hover")
		tt.ClickAt(last.Bounds.X+9, last.Bounds.Y+last.Bounds.H/2)
		tt.Frame()
		if v.page != About || !tt.HasText(v.t("Version")) {
			t.Fatal("cannot reach About after scrolling")
		}
		v.query = "MCP"
		tt.Frame()
		tt.Advance(260 * time.Millisecond)
		if entry, ok := tt.AccessByRole(ui.RoleButton, v.t("MCP")); !ok || entry.Bounds.H < 43 || entry.Bounds.Y < 160 {
			t.Fatalf("filtered result lost under the search box: %+v", entry.Bounds)
		}
	}
}

func TestToolDetailsUseGatewayParameters(t *testing.T) {
	v, tt := fixtureView(375, 812, false)
	v.page, v.detail, v.loaded = MCP, true, true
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
