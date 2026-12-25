package chat

import (
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/testgateway"
	"github.com/sipeed/picoclaw/app/internal/ui/settings"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/agent"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi"
	"github.com/sipeed/picoclaw/pkg/gateway"
	"github.com/sipeed/picoclaw/pkg/pid"
	"github.com/sipeed/picoclaw/pkg/providers"
)

// TestLiveMetadataClient makes a billable request with a real registered model.
// Start a fresh Gateway with only the selected model and no tools or fallbacks.
func TestLiveMetadataClient(t *testing.T) {
	path := os.Getenv("PICOBOT_LIVE_METADATA_CONFIG")
	if path == "" {
		t.Skip("set PICOBOT_LIVE_METADATA_CONFIG to opt in to real inference")
	}
	snapshot, err := config.ReadConfigSnapshot(path)
	if err != nil {
		t.Fatal("could not read test configuration")
	}
	source, err := config.ParseControlConfigSnapshot(path, snapshot.Data, snapshot.Security)
	if err != nil {
		t.Fatal("a current registry configuration is required")
	}
	id := source.Agents.Defaults.ModelName
	if !providers.Eligible(source, id, config.PurposeChat) {
		t.Fatal("missing eligible default model")
	}
	m := *source.ModelRegistry.Model(id)
	// Exercise discovery through the client, even if the source already
	// has cached metadata. Keep any authoritative upstream restrictions.
	m.Discovered = nil
	account := *source.ModelRegistry.Provider(m.ProviderID)
	keys := source.RegistryKeys(account.ID)
	if account.AuthType != "api_key" || len(keys) == 0 || os.Getenv("PICOCLAW_KEY_PASSPHRASE") == "" {
		t.Fatal("requires an API key and temporary credential encryption")
	}
	secret, err := config.ProtectKeys([]string{keys[0].String()})
	if err != nil {
		t.Fatal("could not protect test key")
	}
	home := t.TempDir()
	file := filepath.Join(home, "config.json")
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, file)
	t.Setenv("PICOCLAW_GATEWAY_HOST", "127.0.0.1")
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = filepath.Join(home, "workspace")
	cfg.Agents.Defaults.ContextManager = "legacy"
	cfg.Agents.Defaults.ModelName = id
	cfg.Agents.Defaults.TurnProfile = config.TurnProfileConfig{Enabled: true, Skills: config.TurnProfileBlock{Mode: config.TurnProfileModeOff}, Tools: config.TurnProfileBlock{Mode: config.TurnProfileModeOff}}
	cfg.Heartbeat.Enabled = false
	account.Name = "Live API"
	m.Fallbacks = nil
	m.Name = m.UpstreamID
	cfg.ModelRegistry.Models = []config.RegisteredModel{m}
	cfg.ModelRegistry.Providers = []config.ProviderAccount{account}
	cfg.ProviderSecrets = map[string]config.ProviderSecret{account.ID: secret}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Gateway.Host = "127.0.0.1"
	cfg.Gateway.Port = l.Addr().(*net.TCPAddr).Port
	l.Close()
	if err = config.SaveConfig(file, cfg); err != nil {
		t.Fatal("could not save isolated configuration")
	}
	rt := &gateway.Runtime{Home: home, ConfigPath: file, EnablePico: true, Embedded: true, SuppressBootstrapToken: true, RegisterControlPlane: controlapi.Register}
	if err = rt.Start(t.Context()); err != nil {
		t.Fatal("failed to start Gateway")
	}
	t.Cleanup(func() { _ = rt.Stop(context.Background()) })
	record := pid.ReadPidFileWithCheck(home)
	if record == nil {
		t.Fatal("no Gateway PID")
	}
	probe := &liveChatProbe{}
	if err = rt.AgentLoop().MountHook(agent.NamedHook("metadata-test", probe)); err != nil {
		t.Fatal(err)
	}
	f := connectChatClient(t, testgateway.Local{URL: fmt.Sprintf("http://127.0.0.1:%d", record.Port), Token: record.Token})
	s := f.pane.store
	v := settings.New(s, nil)
	v.Open()
	defer v.Close()
	tt := ui.NewTester(func(c *ui.Context) {
		v.Sync(s.SettingsState())
		th, p := theme.Build(false)
		ui.Themed(c, th).Fill().Children(func() { v.Render(c, p, false, false, func() {}) })
	}, 1180, 1100)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if err = tt.Click("模型供应商"); err != nil {
		t.Fatal(err)
	}
	wait := func(stage string, ready func() bool) {
		t.Helper()
		timer := time.NewTimer(90 * time.Second)
		defer timer.Stop()
		for {
			if stage == "account" || stage == "discovery" {
				tt.Frame()
			}
			f.Frame()
			if ready() {
				return
			}
			if f.pane.snapshot.ChatError != nil {
				t.Fatalf("chat error at %s", stage)
			}
			select {
			case fn := <-f.updates:
				fn()
			case <-timer.C:
				t.Fatalf("timeout at %s: calls=%d replies=%d", stage, probe.requests.Load(), probe.replies.Load())
			}
		}
	}
	wait("account", func() bool { return tt.HasText(m.Name) })
	tt.Advance(time.Second)
	if err = tt.Click("管理 " + m.Name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(time.Second)
	if err = tt.Click("刷新模型能力"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	wait("discovery", func() bool {
		current := rt.ConfigSnapshot().ModelRegistry.Model(id)
		if current == nil {
			return false
		}
		md := current.Metadata()
		return md.Limits.Context > 0 && (tt.HasText("上下文窗口") || tt.HasText("最大输入 Token · "+fmt.Sprint(md.Limits.Input)))
	})
	tt.Advance(time.Second)
	md := rt.ConfigSnapshot().ModelRegistry.Model(id).Metadata()
	if md.Limits.Output <= 0 || len(md.Input) == 0 || len(md.Output) == 0 || !providers.Eligible(rt.ConfigSnapshot(), id, config.PurposeChat) {
		t.Fatal("incomplete discovered model")
	}
	if err := tt.Click("模型参数"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("上下文窗口") || !tt.HasText(fmt.Sprintf("上限 %d", md.Limits.Output)) {
		t.Fatal("limit fields not rendered")
	}
	if err := tt.Click("模型能力"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, label := range []string{"输入模态", "输出模态", "文本"} {
		if !tt.HasText(label) {
			t.Fatalf("missing metadata in native view: %s", label)
		}
	}
	saveE2ESnapshot(t, tt, "live-model-metadata")
	t.Logf("LIVE native settings: model=%s limits=%+v", m.UpstreamID, md.Limits)
	v.Close()
	code := "PICO-" + rand.Text()[:10]
	wait("composer", func() bool {
		snap := f.pane.snapshot
		for _, g := range snap.Gateways {
			if g.ID == snap.ActiveGatewayID {
				return !g.Info.NeedsModel && snap.CanSend && !snap.ChatLoading && !f.pane.connecting
			}
		}
		return false
	})
	f.Advance(time.Second)
	if !f.Focused("消息") {
		f.click(t, "消息")
	}
	f.Type("只回复以下校验码，不要添加其他内容：" + code)
	f.Frame()
	f.click(t, "发送")
	f.Frame()
	t.Logf("LIVE sent: pending=%t rows=%d", f.pane.input.sending, len(f.pane.snapshot.Messages))
	wait("inference", func() bool {
		for _, row := range f.pane.snapshot.Messages {
			if row.Kind == "assistant" && row.Done && strings.TrimSpace(row.Text) == code && !f.pane.snapshot.Typing {
				return true
			}
		}
		return false
	})
	f.Advance(time.Second)
	if probe.replies.Load() < 1 || !f.HasText(code) {
		t.Fatal("no verified model reply rendered")
	}
	f.snapshot(t, "live-model-answer")
	t.Logf("LIVE native chat: model=%s verified=%s requests=%d replies=%d input=%d output=%d", m.UpstreamID, code, probe.requests.Load(), probe.replies.Load(), probe.inputTokens.Load(), probe.outputTokens.Load())
}
