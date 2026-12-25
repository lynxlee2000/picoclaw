package settings

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func fixtureView(width, height int, dark bool) (*View, *ui.Tester) {
	v := New(nil, nil)
	v.Open()
	tt := ui.NewTester(func(c *ui.Context) {
		w, _ := c.Size()
		t, p := theme.BuildAccent(dark, v.Prefs.Value.Accent)
		ui.Themed(c, t).Fill().Children(func() { v.Render(c, p, w < theme.NarrowWidth, false, func() {}) })
	}, width, height)
	tt.SetLocale("zh-Hans")
	tt.SetDark(dark)
	if width >= 1024 {
		tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 66, Bottom: 26})
	}
	return v, tt
}
func fixtureData() client.SettingsSnapshot {
	return client.SettingsSnapshot{Admin: true, CanRead: true, SecureStorage: true, Audio: protocol.AudioStatus{
		Provider: "local", CanManage: true, Settings: protocol.AudioSettings{Provider: "auto", Device: "auto", VADEnabled: true, IdleTimeoutSeconds: 300},
		AudioModel: protocol.AudioModel{ID: "qwen3-asr-0.6b-q8", Name: "Qwen3-ASR 0.6B · Q8", Status: "installed", Installed: true},
	}}
}
func saveView(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("PICOBOT_SNAPSHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}
func TestNativeSettingsLayouts(t *testing.T) {
	for _, wh := range [][2]int{{1024, 939}, {1160, 760}, {760, 530}, {375, 812}, {320, 640}} {
		for _, dark := range []bool{false, true} {
			width, height := wh[0], wh[1]
			t.Run(fmt.Sprintf("%dx%d-dark-%t", width, height, dark), func(t *testing.T) {
				v, tt := fixtureView(width, height, dark)
				tt.Frame()
				for _, name := range []string{"网关连接", "隐私与安全", "底部连接状态"} {
					if tt.HasText(name) {
						t.Fatal(name)
					}
				}
				for i, p := range pages {
					label := v.t(p.label)
					if _, ok := tt.AccessByRole(ui.RoleButton, label); !ok {
						t.Fatalf("missing page button %d %s: %v", i, label, tt.Texts())
					}
					if err := tt.Click(label); err != nil {
						t.Fatal(err)
					}
					v.data = fixtureData()
					v.loaded = true
					v.idle = "300"
					tt.Frame()
					tt.Advance(200 * time.Millisecond)
					if v.page != Page(i) {
						t.Fatalf("page %v wanted %d", v.page, i)
					}
					if v.page == Voice {
						if !tt.HasText("云端模型") || !tt.HasText("空闲释放") {
							t.Fatalf("missing auto settings: %v", tt.Texts())
						}
						if box, ok := tt.Find("转写方式"); !ok || box.X < 0 || box.X+box.W > float32(width) {
							t.Fatalf("mode clipped: %+v", box)
						}
					}
					saveView(t, tt, fmt.Sprintf("%dx%d-%t-%s", width, height, dark, p.label))
					if width < 1024 {
						if err := tt.Click("返回"); err != nil {
							t.Fatal(err)
						}
						tt.Frame()
						if v.detail {
							t.Fatal("narrow back did not restore list")
						}
					}
				}
			})
		}
	}
}
func TestSettingsSearchTouchAndPreferences(t *testing.T) {
	v, tt := fixtureView(375, 812, false)
	tt.Frame()
	if err := tt.Click("搜索设置"); err != nil {
		t.Fatal(err)
	}
	tt.Type("主题色")
	tt.Frame()
	if !tt.HasText("通用设置") || tt.HasText("语音输入") {
		t.Fatal(tt.Texts())
	}
	box, ok := tt.Find("通用设置")
	if !ok {
		t.Fatal("missing general")
	}
	tt.FingerDown(box.X+4, box.Y+5)
	tt.FingerUp(box.X+4, box.Y+5)
	tt.Frame()
	if err := tt.Click("深色"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("蓝色"); err != nil {
		t.Fatal(err)
	}
	if v.Prefs.Value.Appearance != "dark" || v.Prefs.Value.Accent != 1 {
		t.Fatalf("did not save: %+v", v.Prefs.Value)
	}
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	if v.query != "主题色" || v.detail {
		t.Fatal("lost query")
	}
	for _, blocked := range []string{"隐私与安全", "网关连接", "底部连接状态"} {
		v.query = blocked
		tt.Frame()
		if !tt.HasText("未找到相关设置") {
			t.Fatalf("query %s: %s", blocked, strings.Join(tt.Texts(), ","))
		}
	}
}
func TestVoiceModeVisibility(t *testing.T) {
	v, tt := fixtureView(1024, 939, false)
	v.page = Voice
	v.idle = "300"
	v.data = fixtureData()
	v.loaded = true
	for _, mode := range []string{"auto", "local", "cloud"} {
		v.data.Audio.Settings.Provider = mode
		tt.Frame()
		_, selector := tt.AccessByRole(ui.RolePopUpButton, v.t("Cloud"))
		if tt.HasText("语音活动检测") != (mode != "cloud") || selector != (mode != "local") {
			t.Fatalf("%s: %+v", mode, tt.Texts())
		}
		saveView(t, tt, "voice-"+mode)
	}
}

func TestSettingsRepeatedLabelsKeepIndependentControls(t *testing.T) {
	v, tt := fixtureView(1024, 939, false)
	v.data = fixtureData()
	v.page = Accounts
	v.loaded = true
	for _, id := range []string{"first", "second"} {
		account := protocol.AccountView{ModelCount: 2}
		account.ID, account.Name, account.Protocol, account.AuthType, account.APIBase = id, "same", "openai", "api_key", "http://localhost:1234/v1"
		v.data.Accounts = append(v.data.Accounts, account)
		for _, upstream := range []string{"Vendor/Case", "vendor/Case"} {
			m := protocol.ModelView{}
			m.ProviderName, m.Name, m.ID, m.ProviderID, m.UpstreamID = account.Name, "same title", id+"-"+upstream, id, upstream
			v.data.Models = append(v.data.Models, m)
		}
	}
	tt.Frame()
	if v.modelLabel(v.data.Models[0]) == v.modelLabel(v.data.Models[2]) {
		t.Fatal("same-named account selectors must be distinct")
	}
	if !tt.HasText("same title") {
		t.Fatal("models missing")
	}
	v.accountForm(&v.data.Accounts[0])
	tt.Frame()
	tt.Advance(180 * time.Millisecond)
	for i := 0; i < 2; i++ {
		if err := tt.Click(v.t("AddKey")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if len(v.form.override) != 2 {
		t.Fatal("cannot configure three separate keys")
	}
	v.form.secret = "test-only"
	v.form.override[0] = "second"
	v.Back()
	if v.form.open || v.form.secret != "" || len(v.form.override) != 0 {
		t.Fatal("discarded form retained key material")
	}
}

func TestNarrowEditorKeepsFocusedKeyAboveKeyboard(t *testing.T) {
	v, tt := fixtureView(375, 812, false)
	v.page, v.detail, v.loaded = Accounts, true, true
	v.data = fixtureData()
	v.data.SecureStorage = false
	v.data.Protocols = []client.ProtocolChoice{{ID: "openai", Name: "OpenAI"}}
	tt.SetInsets(44, 0, 34, 0)
	v.accountForm(nil)
	tt.Frame()
	tt.Advance(220 * time.Millisecond)
	input, ok := tt.AccessByRole(ui.RoleTextField, v.t("Key"))
	if !ok {
		t.Fatal("missing API key editor")
	}
	x, y := input.Bounds.X+10, input.Bounds.Y+input.Bounds.H/2
	tt.FingerDown(x, y)
	tt.FingerUp(x, y)
	tt.Frame()
	tt.SetInsets(44, 0, 306, 0)
	tt.Advance(350 * time.Millisecond)
	tt.Type("dummy-value")
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if v.form.secret != "dummy-value" {
		t.Fatal("lost focus when keyboard appeared")
	}
	saveView(t, tt, "mobile-keyboard")
	caret, ok := tt.TextCaret()
	if !ok || caret.Y+caret.H > 812-306 || caret.Y < 44 {
		t.Fatalf("editor is under the keyboard: %+v present=%t", caret, ok)
	}
	if save, ok := tt.AccessByRole(ui.RoleButton, v.t("Save")); !ok || save.Bounds.Y+save.Bounds.H > 812-306 {
		t.Fatalf("save under keyboard: %+v", save.Bounds)
	}
	if strings.Contains(strings.Join(tt.Texts(), ""), "dummy-value") {
		t.Fatal("unmasked secret")
	}
	tt.SetInsets(44, 0, 34, 0)
	if !v.Back() || v.form.secret != "" {
		t.Fatal("back should discard credentials")
	}
	tt.SetSize(1160, 760)
	tt.Frame()
	if v.page != Accounts || v.narrow {
		t.Fatal("resize lost current page")
	}
}

func TestSettingsViewerAndEmptyStates(t *testing.T) {
	v, tt := fixtureView(375, 812, true)
	v.page, v.detail, v.loaded = Voice, true, true
	v.data = fixtureData()
	v.data.Admin = false
	v.data.Audio.CanManage = false
	v.data.Audio.Status = "not_installed"
	v.data.Audio.Installed = false
	v.idle = "300"
	tt.Frame()
	for _, label := range []string{"Download", "Delete", "Load"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, v.t(label)); ok {
			t.Fatalf("non-admin can see %s", label)
		}
	}
	if !tt.HasText(v.t("ReadOnly")) {
		t.Fatal("missing permissions notice")
	}
	saveView(t, tt, "voice-read-only")
	v.page = Models
	v.loaded = false
	v.data = client.SettingsSnapshot{}
	tt.Frame()
	if !tt.HasText(v.t("Offline")) || tt.HasText(v.t("EmptyModels")) {
		t.Fatal("offline and empty states collapsed")
	}
	saveView(t, tt, "models-offline")
}

func TestSearchExcludesUnavailableActions(t *testing.T) {
	v, _ := fixtureView(1160, 760, false)
	v.locale = "zh-Hans"
	v.permissionsKnown, v.canRead, v.canManage = true, true, false
	v.query = v.t("Import")
	if v.matchesPage(Skills) {
		t.Fatal("read-only user can search for import")
	}
	v.canManage = true
	if !v.matchesPage(Skills) {
		t.Fatal("admin cannot find import")
	}
	v.query = v.t("AutoMatch")
	v.voiceMode = "local"
	if v.matchesPage(Voice) {
		t.Fatal("hidden cloud selector indexed in local mode")
	}
	v.query = "Qwen3-ASR"
	v.voiceMode = "cloud"
	if v.matchesPage(Voice) {
		t.Fatal("hidden local model indexed in cloud mode")
	}
	v.voiceMode = "auto"
	if !v.matchesPage(Voice) {
		t.Fatal("local model unavailable in automatic mode")
	}
}

func TestNativeStackKeepsListStateUnderDetail(t *testing.T) {
	v := New(nil, nil)
	v.Open()
	count := 0
	v.PresentDetail = func() { count++ }
	v.DismissDetail = v.DetailClosed
	list := ui.NewTester(func(c *ui.Context) {
		th, p := theme.Build(false)
		ui.Themed(c, th).Fill().Children(func() { v.RenderNativeList(c, p, func() {}) })
	}, 390, 844)
	list.SetLocale("zh-Hans")
	list.Frame()
	if err := list.Click("搜索设置"); err != nil {
		t.Fatal(err)
	}
	list.Type("主题色")
	list.Frame()
	if err := list.Click("通用设置"); err != nil {
		t.Fatal(err)
	}
	if count != 1 || !v.detail || v.DetailTitle("zh-Hans") != "通用设置" {
		t.Fatal("missing native push")
	}
	detail := ui.NewTester(func(c *ui.Context) {
		th, p := theme.Build(false)
		ui.Themed(c, th).Fill().Children(func() { v.Render(c, p, true, true, func() {}) })
	}, 390, 844)
	detail.SetLocale("zh-Hans")
	detail.Frame()
	if !detail.HasText("浅色") || detail.HasText("返回") || detail.HasText("搜索设置") {
		t.Fatal("detail duplicated list or native back controls")
	}
	list.Frame()
	if !list.HasText("搜索设置") || list.HasText("颜色预览") || list.HasText("浅色") {
		t.Fatal("detail replaced underlying list")
	}
	if !v.Back() || v.detail || v.query != "主题色" {
		t.Fatal("lost query on native pop")
	}
	list.Frame()
	if !list.HasText("通用设置") || list.HasText("语音输入") {
		t.Fatal("filter lost on return")
	}
}

func TestSettingsNavigationGlyphs(t *testing.T) {
	seen := make(map[string]bool)
	for _, page := range pages {
		if !icons.Known(page.icon) || seen[page.icon] {
			t.Errorf("%s has missing or repeated glyph %q", page.label, page.icon)
		}
		seen[page.icon] = true
	}
	for page, glyph := range map[Page]string{General: "sliders", Accounts: "server", Tools: "wrench"} {
		if pages[page].icon != glyph {
			t.Errorf("wrong glyph for %s: %q, want %q", pages[page].label, pages[page].icon, glyph)
		}
	}
}

func TestSettingsLoadingAndRefresh(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		v, tt := fixtureView(375, 812, true)
		tt.SetPreferences(ui.Preferences{ReduceMotion: reduced})
		v.page, v.detail, v.busy = Voice, true, true
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		if _, ok := tt.AccessByRole(ui.RoleStatus, v.t("Loading")); !ok || tt.HasText(v.t("Offline")) || tt.HasText(v.t("EmptyModels")) {
			t.Fatalf("expected an accessible loading layout: %v", tt.Texts())
		}
		if _, ok := tt.AccessByRole(ui.RoleSwitch, v.t("Vad")); ok {
			t.Fatal("loading layout must not offer fake controls")
		}
		if tt.FramePending() == reduced {
			t.Fatalf("loading motion ignored ReduceMotion=%v", reduced)
		}
		saveView(t, tt, "loading-voice-narrow")
		v.data, v.loaded, v.idle = fixtureData(), true, "300"
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleStatus, v.t("Loading")); ok || !tt.HasText(v.t("Idle")) {
			t.Fatal("same-page refresh replaced the settings")
		}
		v.resetRemote()
		tt.Frame()
		if !tt.HasText(v.t("Offline")) || tt.HasText(v.t("Idle")) {
			t.Fatal("disconnect left old content visible")
		}
	}
}
