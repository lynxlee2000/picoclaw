package settings

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/testgateway"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi"
	"github.com/sipeed/picoclaw/pkg/gateway"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/pid"
	"github.com/sipeed/picoclaw/pkg/skills"
)

// Exercise native controls through the real control plane, including versioned
// writes, runtime reload and readback. Only the external provider is scripted.
func startSettingsGateway(t *testing.T) (testgateway.Local, string) {
	t.Helper()
	return startConfiguredSettingsGateway(t, nil)
}

func startConfiguredSettingsGateway(t *testing.T, configure func(*config.Config)) (testgateway.Local, string) {
	t.Helper()
	level := logger.GetLevel()
	t.Cleanup(func() { logger.SetLevel(level) })
	home := t.TempDir()
	path := filepath.Join(home, "config.json")
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, path)
	t.Setenv("PICOCLAW_GATEWAY_HOST", "127.0.0.1")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = filepath.Join(home, "workspace")
	cfg.Agents.Defaults.ContextManager = "legacy"
	cfg.Gateway.Host = "127.0.0.1"
	cfg.Gateway.Port = port
	cfg.Heartbeat.Enabled = false
	if configure != nil {
		configure(cfg)
	}
	if err := config.SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	rt := &gateway.Runtime{Home: home, ConfigPath: path, EnablePico: true, Embedded: true, SuppressBootstrapToken: true, RegisterControlPlane: controlapi.Register}
	if err := rt.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := rt.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	record := pid.ReadPidFileWithCheck(home)
	if record == nil {
		t.Fatal("no Gateway PID file")
	}
	return testgateway.Local{URL: fmt.Sprintf("http://127.0.0.1:%d", record.Port), Token: record.Token}, path
}

func TestSettingsNativeRegistryFlow(t *testing.T) {
	key := filepath.Join(t.TempDir(), "test-material")
	if err := os.WriteFile(key, []byte("only for settings tests"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PICOCLAW_SSH_KEY_PATH", key)
	t.Setenv("PICOCLAW_KEY_PASSPHRASE", "test-only")
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-fixture" || r.URL.Path != "/v1/models" {
			t.Error("unexpected upstream request")
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"Only/Text","input_modalities":["text"],"capabilities":{"chat":true}},{"id":"Other/Model"}]}`))
	}))
	defer endpoint.Close()
	local, path := startSettingsGateway(t)
	s := store.NewAppStore(t.Context(), nil, local)
	defer s.Close()
	events := make(chan func(), 256)
	s.Dispatch = func(fn func()) {
		select {
		case events <- fn:
		case <-t.Context().Done():
		}
	}
	v := New(s, nil)
	s.Notify = func(store.Change) { v.Sync(s.SettingsState()) }
	if res := <-s.ConnectLocal(); res.Err != nil {
		t.Fatal(res.Err)
	}
	v.Open()
	defer v.Close()
	tt := ui.NewTester(func(c *ui.Context) {
		w, _ := c.Size()
		th, p := theme.Build(false)
		ui.Themed(c, th).Fill().Children(func() { v.Render(c, p, w < theme.NarrowWidth, false, func() {}) })
	}, 1024, 939)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	wait := func(ready func() bool) {
		t.Helper()
		if v.busy && !v.loaded {
			if tt.HasText(v.t("Saved")) {
				t.Error("the previous page's confirmation covered the loading layout")
			}
			status, ok := tt.AccessByRole(ui.RoleStatus, v.t("Loading"))
			if !ok || status.Bounds.W < 300 || status.Bounds.H < 100 {
				t.Fatalf("missing loading layout for %s: %+v, %v", pages[v.page].label, status.Bounds, tt.Texts())
			}
			saveView(t, tt, "loading-"+pages[v.page].label)
		}
		timeout := time.NewTimer(10 * time.Second)
		defer timeout.Stop()
		for !ready() {
			select {
			case fn := <-events:
				fn()
			case <-timeout.C:

				t.Fatalf("settings timed out: %s, busy %t, %q", v.problem, v.busy, tt.Texts())
			}
			tt.Frame()
		}
		tt.Frame()
		tt.Advance(180 * time.Millisecond)
		if _, ok := tt.AccessByRole(ui.RoleStatus, v.t("Loading")); ok {
			t.Fatal("the loading placeholder remained after the request")
		}
	}
	click := func(label string) {
		t.Helper()

		b, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok {

			t.Fatalf("missing %q %v", label, tt.Texts())
		}
		tt.ClickAt(b.Bounds.X+b.Bounds.W/2, b.Bounds.Y+b.Bounds.H/2)
		tt.Frame()
		tt.Advance(200 * time.Millisecond)
	}
	deleteFromMenu := func() {
		t.Helper()
		if _, ok := tt.AccessByRole(ui.RoleMenuButton, v.t("More")); !ok {
			t.Fatal("missing actions menu")
		}
		if err := tt.Click(v.t("More")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(200 * time.Millisecond)
		saveView(t, tt, "gateway-menu-"+pages[v.page].label)
		if err := tt.Click(v.t("Delete")); err != nil {
			t.Fatalf("missing delete menu: %v, %v", err, tt.Texts())
		}
		tt.Frame()
		tt.Advance(200 * time.Millisecond)
	}
	fill := func(label, value string) {
		t.Helper()

		b, ok := tt.AccessByRole(ui.RoleTextField, label)
		if !ok {
			t.Fatalf("missing field %q %v", label, tt.Texts())
		}
		tt.ClickAt(b.Bounds.X+b.Bounds.W/2, b.Bounds.Y+b.Bounds.H/2)
		tt.Type(value)
		tt.Frame()
	}
	// No queued completion has run yet. Only the last page should win.
	click("语音输入")
	click("工具")
	click("模型供应商")
	wait(func() bool { return v.loaded && !v.busy })
	if v.page != Accounts || len(v.data.Protocols) == 0 || tt.HasText(v.t("Mode")) || tt.HasText(v.t("MCPOn")) {
		t.Fatal("a late response replaced the selected page")
	}
	click("添加供应商")
	saveView(t, tt, "gateway-account-editor")
	fill("显示名称", "Laboratory")
	fill("API 地址", endpoint.URL+"/v1")
	fill("API 密钥", "test-fixture")
	click("保存")
	wait(func() bool { return !v.busy && len(v.data.Accounts) == 1 })
	if v.form.secret != "" || len(v.data.Models) != 0 {
		t.Fatal("secret retained or implicit catalog fetch")
	}
	openKeys := func() {
		t.Helper()
		click("连接配置")
		wait(func() bool { return !v.busy })
		if v.form.secret != "test-fixture" || v.form.keyView.visible != 0 {
			t.Fatal("password not loaded or not masked")
		}
	}
	erase := func() {
		t.Helper()
		b, ok := tt.AccessByRole(ui.RoleTextField, v.t("Key"))
		if !ok {
			t.Fatal("key field missing")
		}
		tt.ClickAt(b.Bounds.X+10, b.Bounds.Y+b.Bounds.H/2)
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
		if v.form.secret != "" || v.ask || v.busy {
			t.Fatal("erase should only update draft")
		}
	}
	openKeys()
	saveView(t, tt, "saved-key")
	click("查看密钥")
	if v.form.keyView.visible != 1 {
		t.Fatal("key not visible")
	}
	b, _ := tt.AccessByRole(ui.RoleTextField, v.t("Key"))
	tt.ClickAt(b.Bounds.X+10, b.Bounds.Y+b.Bounds.H/2)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(ui.Cmd, ui.KeyC)
	tt.Frame()
	if tt.Clipboard() != "test-fixture" {
		t.Fatal("native copy from plaintext failed")
	}
	click("隐藏密钥")
	if v.form.keyView.visible != 0 || v.form.secret != "test-fixture" {
		t.Fatal("hide lost content")
	}
	erase()
	click("关闭")
	openKeys()
	erase()
	click("保存")
	wait(func() bool { return !v.busy && !v.form.open })
	if v.data.Accounts[0].Configured || len(v.data.Accounts[0].KeyPreviews) > 0 {
		t.Fatal("saved empty field kept the key")
	}
	click("连接配置")
	fill("API 密钥", "test-fixture")
	click("保存")
	wait(func() bool { return !v.busy && !v.form.open })
	openKeys()
	click("保存")
	wait(func() bool { return !v.busy && !v.form.open })
	click("获取模型")
	wait(func() bool { return !v.busy && len(v.data.Models) == 2 })
	if v.data.Models[0].Enabled {
		t.Fatal("implicit enable")
	}
	saveView(t, tt, "gateway-providers")
	click("管理 Other/Model")
	saveView(t, tt, "unmatched-model")
	click("输入模态 文本")
	click("输入模态 图片")
	click("输出模态 文本")
	click("保存")
	wait(func() bool { return !v.busy && !v.form.open })
	if !v.data.Models[1].Capabilities["vision"] || !v.data.Models[1].Capabilities["chat"] {
		t.Fatal("missing saved model capabilities")
	}
	click("管理 Other/Model")
	if err := tt.Click(v.t("Capabilities")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	click("输入模态 图片")
	click("输入模态 文本")
	click("输出模态 文本")
	click("保存")
	wait(func() bool { return !v.busy && !v.form.open })
	if v.data.Models[1].Overrides.Custom() || v.data.Models[1].Capabilities["chat"] {
		t.Fatal("override reset failed")
	}
	if err := tt.Click("管理 Only/Text"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	fill("上下文窗口", "65536")
	fill("最大输出", "2048")
	click("保存")
	wait(func() bool { return !v.busy && !v.form.open })
	saved := v.data.Models[0].Params
	if saved.ContextWindow == nil || *saved.ContextWindow != 65536 || saved.MaxTokens == nil || *saved.MaxTokens != 2048 {
		t.Fatalf("model limits did not persist: %+v", saved)
	}
	if err := tt.Click("管理 Only/Text"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if *v.form.values["context_window"] != "65536" || *v.form.values["max_tokens"] != "2048" {
		t.Fatal("saved limits missing on reopen")
	}
	click("取消")
	tt.Advance(300 * time.Millisecond)
	toggle, ok := tt.AccessByRole(ui.RoleSwitch, "启用 Only/Text")
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.ClickAt(toggle.Bounds.X+toggle.Bounds.W/2, toggle.Bounds.Y+toggle.Bounds.H/2)
	tt.Frame()
	wait(func() bool { return v.ask && !v.busy })
	if v.data.Default != "" {
		t.Fatal("implicit default")
	}
	click("设为默认")
	wait(func() bool { return !v.busy && v.data.Default == v.data.Models[0].ID })
	click("模型配置")
	wait(func() bool { return v.loaded && !v.busy })
	saveView(t, tt, "gateway-models")
	if vision, ok := tt.AccessByRole(ui.RolePopUpButton, "图片理解"); !ok || !vision.Disabled {
		t.Fatal("text-only catalog enabled a vision selector")
	}
	// Exercise the debounced editor and make a second edit before the UI
	// dispatches the completion of the first one.
	click("调整参数")
	fill("采样温度", "0")
	if v.writing {
		t.Fatal("continuous typing was not debounced")
	}
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	if !v.writing {
		t.Fatalf("the editor did not submit a valid zero: %+v", v.problem)
	}
	fill("最大输出", "48")
	tt.Advance(600 * time.Millisecond)
	wait(func() bool { return !v.busy && v.data.Global.Temperature != nil && v.data.Global.MaxTokens != nil })
	if *v.data.Global.Temperature != 0 || *v.data.Global.MaxTokens != 48 || !v.form.open {
		t.Fatal("lost a newer edit")
	}
	saveView(t, tt, "gateway-global-params")
	// A stale editor must refresh and ask for a new decision. It cannot
	// resubmit its value using the newly read version.
	v.data.ETag = "outdated"
	fill("上下文窗口", "4096")
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	wait(func() bool { return !v.busy && !v.form.open })
	if v.data.Global.ContextWindow != nil || v.problem != v.t("UpdatedElsewhere") {
		t.Fatalf("conflict did not restore latest value: %q", v.problem)
	}
	click("语音输入")
	wait(func() bool { return v.loaded && !v.busy })
	saveView(t, tt, "gateway-voice")
	if v.idle != "300" {
		t.Fatalf("idle seconds = %q", v.idle)
	}
	click("工具")
	wait(func() bool { return v.loaded && !v.busy })
	if err := tt.Click("MCP 服务"); err != nil {
		t.Fatalf("missing MCP segment: %v", err)
	}
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	click("添加服务")
	fill("服务名称", "laboratory")
	fill("服务地址", "http://127.0.0.1:4040/mcp")
	click("保存")
	wait(func() bool { return !v.busy && len(v.data.MCP.Servers) == 1 })
	service := v.data.MCP.Servers[0]
	if service.Enabled || service.Status != "disabled" || service.URL != "http://127.0.0.1:4040/mcp" {
		t.Fatalf("unexpected server state %+v", service)
	}
	saveView(t, tt, "gateway-mcp")
	click("可用工具")

	if !tt.HasText(v.t("NoTools")) {
		t.Fatal("invented tools on a disabled server")
	}
	click("关闭")
	click("技能")
	wait(func() bool { return v.loaded && !v.busy })
	click("导入技能")
	fill("技能名称", "pb1-sample")
	fill("粘贴 SKILL.md 内容", "---\nname: pb1-sample\ndescription: Settings test\n---\n# Local guide\n\nUse the settings page.")

	saveView(t, tt, "gateway-skill-import")
	click("保存")

	sampleIndex := func() int {
		for i, s := range v.data.Skills {
			if s.Name == "pb1-sample" {
				return i
			}
		}
		return -1
	}
	wait(func() bool { return !v.busy && sampleIndex() >= 0 })
	item := v.data.Skills[sampleIndex()]

	if !item.Enabled || item.Source != "workspace" || item.ID == "" {
		t.Fatal("missing real skill metadata")
	}
	v.filter = item.Name
	tt.Frame()
	saveView(t, tt, "gateway-skills")
	click("查看")
	if _, ok := tt.AccessByRole(ui.RoleStatus, v.t("LoadingSkill")); !ok {
		t.Fatal("skill opens without a skeleton")
	}
	saveView(t, tt, "loading-skill-detail")
	click("关闭")
	if v.form.open || v.busy {
		t.Fatal("closing the pending dialog did not cancel the read")
	}
	click("查看")
	wait(func() bool { return v.form.open && !v.busy })
	if v.form.body != "# Local guide\n\nUse the settings page." || v.form.details == v.form.body {
		t.Fatal("reading view leaked frontmatter or lost raw source")
	}
	saveView(t, tt, "gateway-skill-read")
	if err := tt.Click(v.t("Markdown")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if v.form.tab != 1 {
		t.Fatal("missing raw Markdown tab")
	}
	saveView(t, tt, "gateway-skill-markdown")
	toggle, ok = tt.AccessByRole(ui.RoleSwitch, "启用 pb1-sample")
	if !ok {
		t.Fatal("detail header lost its skill switch")
	}
	tt.ClickAt(toggle.Bounds.X+toggle.Bounds.W/2, toggle.Bounds.Y+toggle.Bounds.H/2)
	tt.Frame()
	wait(func() bool { return !v.busy && sampleIndex() >= 0 && !v.data.Skills[sampleIndex()].Enabled })
	if v.form.tab != 1 || !v.form.open {
		t.Fatal("toggle lost detail state")
	}
	reloaded, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(reloaded.DisabledSkills, item.ID) {
		t.Fatal("skill state not persisted")
	}
	if _, available := skills.NewSkillsLoader(reloaded.WorkspacePath(), "", "").WithDisabled(reloaded.DisabledSkills).LoadSkill(item.Name); available {
		t.Fatal("disabled skill still executable")
	}
	click("关闭")
	deleteFromMenu()
	if !v.ask {
		t.Fatal("deletion did not ask for confirmation")
	}
	click("取消")
	if sampleIndex() < 0 || v.writing {
		t.Fatal("cancellation changed the skill")
	}
	click("模型供应商")
	wait(func() bool { return v.loaded && !v.busy })
	deleteFromMenu()
	wait(func() bool { return !v.busy && v.form.kind == "impact" })
	if len(v.form.refs) != 1 || v.form.refs[0].Path != "agents.defaults.model_name" {
		t.Fatal("wrong deletion preview")
	}
	saveView(t, tt, "gateway-impact")
	click("解除引用")
	if !v.ask || v.data.Default == "" {
		t.Fatal("released without confirmation")
	}
	click("解除引用")
	wait(func() bool { return !v.busy && v.data.Default == "" })
	if len(v.data.Accounts) != 1 || len(v.data.Models) != 2 {
		t.Fatal("release unexpectedly deleted a model")
	}
	deleteFromMenu()
	wait(func() bool { return !v.busy && v.ask })
	click("取消")
	if v.writing || len(v.data.Accounts) != 1 {
		t.Fatal("canceling deletion performed a write")
	}
	deleteFromMenu()
	wait(func() bool { return !v.busy && v.ask })
	click("删除")
	wait(func() bool { return !v.busy && len(v.data.Accounts) == 0 })
	reloaded, err = config.LoadConfig(path)
	if err != nil || len(reloaded.ModelRegistry.Models) != 0 || len(reloaded.ProviderSecrets) != 0 || len(reloaded.DisabledSkills) == 0 || len(reloaded.Tools.MCP.Servers) != 1 {
		t.Fatal("provider cascade lost unrelated state or retained secrets")
	}

}
