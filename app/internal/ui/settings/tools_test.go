package settings

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/config"
)

func TestUnifiedToolsBuiltInAndMCPFlow(t *testing.T) {
	local, cfgPath := startSettingsGateway(t)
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
		th, p := theme.Build(false)
		ui.Themed(c, th).Fill().Children(func() { v.Render(c, p, false, false, func() {}) })
	}, 1180, 760)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	wait := func(cond func() bool) {
		t.Helper()
		timeout := time.NewTimer(10 * time.Second)
		defer timeout.Stop()
		for !cond() {
			select {
			case fn := <-events:
				fn()
			case <-timeout.C:
				t.Fatalf("condition timed out: page=%d tab=%d busy=%v loaded=%v problem=%q", v.page, v.toolsTab, v.busy, v.loaded, v.problem)
			}
			tt.Frame()
		}
		tt.Frame()
		tt.Advance(180 * time.Millisecond)
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q failed: %v (texts=%v)", label, err, tt.Texts())
		}
		tt.Frame()
		tt.Advance(200 * time.Millisecond)
	}

	click("工具")
	wait(func() bool { return v.loaded && !v.busy && len(v.data.Tools) > 0 })
	if v.page != Tools || v.toolsTab != 0 {
		t.Fatalf("expected Tools page built-in tab, got page=%d tab=%d", v.page, v.toolsTab)
	}
	if !tt.HasText("read_file") || !tt.HasText("exec") {
		t.Fatalf("missing built-in tools in view: %v", tt.Texts())
	}

	// Filter to read_file and open its detail modal to inspect gateway parameters.
	v.filter = "read_file"
	tt.Frame()
	if !tt.HasText("read_file") || tt.HasText("web_search") {
		t.Fatalf("filter failed: %v", tt.Texts())
	}
	click(v.t("Review"))
	if !v.form.open || v.form.kind != "toolInfo" || v.form.id != "read_file" {
		t.Fatalf("tool detail modal did not open: %+v", v.form)
	}
	if !tt.HasText(v.t("ToolParams")) {
		t.Fatalf("expected input parameter section in built-in tool modal: %v", tt.Texts())
	}
	click("关闭")

	// Open Web Search config modal, switch provider to sogou, and save.
	v.filter = "web_search"
	tt.Frame()
	click(v.t("Configure"))
	if !v.form.open || v.form.kind != "webSearch" {
		t.Fatalf("web search modal did not open: %+v", v.form)
	}
	v.form.webSearch.provider = "sogou"
	v.form.webSearch.preferNative = true
	click("保存")
	wait(func() bool { return !v.busy && !v.form.open && v.data.WebSearch.Provider == "sogou" })

	// Open Exec guardrail modal, switch to Command Tester tab, and run a live check.
	v.filter = "exec"
	tt.Frame()
	click(v.t("Configure"))
	if !v.form.open || v.form.kind != "execConfig" {
		t.Fatalf("exec modal did not open: %+v", v.form)
	}
	click(v.t("ExecTestTab"))
	v.form.exec.testCommand = "ls -la"
	tt.Frame()
	click(v.t("ExecTestRun"))
	wait(func() bool { return !v.busy && v.form.exec != nil && v.form.exec.testResult != nil })
	click("关闭")

	// Open global tool security modal and save allowed read path.
	v.filter = ""
	tt.Frame()
	click(v.t("ToolSecurity"))
	if !v.form.open || v.form.kind != "toolSecurity" {
		t.Fatalf("tool security modal did not open: %+v", v.form)
	}
	v.form.security.allowRead = "/tmp/picobot-docs"
	click("保存")
	wait(func() bool {
		return !v.busy && !v.form.open && slices.Contains(v.data.ToolSecurity.AllowReadPaths, "/tmp/picobot-docs")
	})

	// Switch to MCP segment inside the same Tools page.
	click("MCP 服务")
	if v.toolsTab != 1 || !tt.HasText(v.t("MCPOn")) {
		t.Fatalf("failed switching to MCP segment: tab=%d texts=%v", v.toolsTab, tt.Texts())
	}

	reloaded, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Tools.Web.Provider != "sogou" || !reloaded.Tools.Web.PreferNative {
		t.Fatalf("persisted web search config mismatch: %+v", reloaded.Tools.Web)
	}
	if !slices.Contains(reloaded.Tools.AllowReadPaths, "/tmp/picobot-docs") {
		t.Fatalf("persisted allow_read_paths mismatch: %v", reloaded.Tools.AllowReadPaths)
	}
}

func TestBuiltinToolsNarrowStatusFilterAndReadOnly(t *testing.T) {
	writeOn := true
	v, tt := fixtureView(375, 812, false)
	v.page, v.toolsTab, v.detail, v.loaded = Tools, 0, true, true
	v.data = fixtureData()
	v.data.Tools = []client.BuiltinTool{
		{Name: "read_file", Description: "Read workspace files", Category: "filesystem", Status: "enabled"},
		{Name: "spawn", Description: "Spawn subagents", Category: "agents", Status: "blocked", ReasonCode: "requires_subagent"},
		{Name: "short_grep", Description: "Search compressed history", Category: "memory", Status: "enabled", ReadOnly: true},
		{Name: "self", Description: "Inspect config", Category: "introspection", Status: "enabled", WriteEnabled: &writeOn},
	}
	tt.Frame()
	tt.Advance(250 * time.Millisecond)

	// Blocked reason must be visible in text (never tooltip-only).
	if !tt.HasText(v.t("ToolReasonSubagent")) {
		t.Fatalf("missing visible blocked reason in %v", tt.Texts())
	}
	// Read-only tool must not render an enable switch and must show "Automatic" only once.
	if _, ok := tt.AccessByRole(ui.RoleSwitch, v.t("Enable")+" short_grep"); ok {
		t.Fatal("read-only tool rendered an enable switch")
	}
	autoCount := 0
	for _, txt := range tt.Texts() {
		if txt == v.t("ToolAutomatic") {
			autoCount++
		}
	}
	if autoCount != 1 {
		t.Fatalf("expected exactly 1 Automatic badge for 1 read-only tool, got %d in %v", autoCount, tt.Texts())
	}
	// Filter by Blocked status.
	v.toolStatus = 3
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("spawn") || tt.HasText("read_file") {
		t.Fatalf("blocked filter failed: %v", tt.Texts())
	}
	if tt.FramePending() {
		t.Fatal("view did not settle")
	}
	// Verify no focusable element clips horizontally at phone width.
	for _, node := range tt.AccessAll() {
		b := node.Bounds
		if node.Focusable && b.W > 0 && b.H > 0 && (b.X < -1 || b.X+b.W > 376) {
			t.Errorf("clipped %q at mobile width: %+v", node.Name, b)
		}
	}
	if !strings.Contains(strings.Join(tt.Texts(), " "), "spawn") {
		t.Fatal("spawn missing after mobile layout pass")
	}
}
