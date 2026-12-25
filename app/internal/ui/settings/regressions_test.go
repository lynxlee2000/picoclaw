package settings

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// Regression: P0 — When editing an existing provider fails (non-412), secret/override
// must stay intact alongside keyView.originals so retrying Save does not emit remove_slots.
func TestProviderEditFailurePreservesKeysOnRetryAnd412Clears(t *testing.T) {
	var mu sync.Mutex
	patchCalls := 0
	var secondPatchBody map[string]any
	force412 := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/auth/me":
			_ = json.NewEncoder(w).Encode(protocol.Device{ID: "local-pid", Scopes: []string{"*"}})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/config":
			w.Header().Set("ETag", "etag-1")
			_, _ = w.Write([]byte(`{"config":{"model_registry":{}}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/providers":
			w.Header().Set("ETag", "etag-1")
			a := protocol.AccountView{Configured: true, KeyPreviews: []string{"••••1111", "••••2222"}}
			a.ID, a.Name, a.Protocol, a.AuthType, a.APIBase = "prov-1", "Original", "openai", "api_key", "https://api.example.com/v1"
			_ = json.NewEncoder(w).Encode([]protocol.AccountView{a})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			w.Header().Set("ETag", "etag-1")
			_, _ = w.Write([]byte("[]"))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/model-protocols":
			w.Header().Set("ETag", "etag-1")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"protocols":      []client.ProtocolChoice{{ID: "openai", Name: "OpenAI", Base: "https://api.openai.com/v1"}},
				"secure_storage": true,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/info":
			_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "gw-local", CanReadSettings: true, CanManageSettings: true})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/providers/prov-1/keys/0/reveal":
			_, _ = w.Write([]byte(`{"key":"sk-first-secret"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/providers/prov-1/keys/1/reveal":
			_, _ = w.Write([]byte(`{"key":"sk-second-secret"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/v1/providers/prov-1":
			patchCalls++
			if force412 {
				w.WriteHeader(http.StatusPreconditionFailed)
				_, _ = w.Write([]byte(`{"error":{"code":"etag_mismatch"}}`))
				return
			}
			if patchCalls == 1 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"code":"invalid_name","field":"name"}}`))
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&secondPatchBody)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	appStore := store.NewAppStore(context.Background(), nil, fakeLocalHost{url: srv.URL, token: "tok"})
	defer appStore.Close()
	if res := <-appStore.ConnectLocal(); res.Err != nil {
		t.Fatal(res.Err)
	}
	events := make(chan func(), 128)
	appStore.SetDispatch(func(fn func()) { events <- fn })

	v := New(appStore, nil)
	v.Open()
	defer v.Close()
	settle := func() {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for v.busy && time.Now().Before(deadline) {
			select {
			case fn := <-events:
				fn()
			case <-time.After(10 * time.Millisecond):
			}
		}
		if v.busy {
			t.Fatal("timed out waiting for settings task")
		}
	}

	v.show(Accounts)
	settle()
	if len(v.data.Accounts) != 1 {
		t.Fatalf("expected 1 account, got %d", len(v.data.Accounts))
	}

	// Open edit modal and wait for keys to be revealed.
	v.accountForm(&v.data.Accounts[0])
	settle()
	if v.form.secret != "sk-first-secret" || len(v.form.override) != 1 || v.form.override[0] != "sk-second-secret" {
		t.Fatalf("keys did not reveal properly: secret=%q override=%v", v.form.secret, v.form.override)
	}

	// Attempt 1: save fails with 400. Modal stays open and keys MUST be preserved.
	v.form.name = "Bad Name"
	v.submit()
	settle()
	if !v.form.open {
		t.Fatal("expected editor to remain open on 400 error")
	}
	if v.form.secret != "sk-first-secret" || len(v.form.override) != 1 || v.form.override[0] != "sk-second-secret" {
		t.Fatalf("failed write cleared editing keys while keeping originals: secret=%q override=%v originals=%v", v.form.secret, v.form.override, v.form.keyView.originals)
	}

	// Attempt 2: user fixes name and retries Save. Must NOT send remove_slots!
	v.form.name = "Fixed Name"
	v.submit()
	settle()
	mu.Lock()
	body := secondPatchBody
	mu.Unlock()
	if _, hasRemove := body["remove_slots"]; hasRemove {
		t.Fatalf("resubmit after failed save emitted remove_slots and wiped API keys: %+v", body)
	}
	if _, hasAction := body["key_action"]; hasAction {
		t.Fatalf("unchanged keys should not send key_action on retry: %+v", body)
	}

	// 412 conflict MUST clear secret, override, and originals.
	v.accountForm(&v.data.Accounts[0])
	settle()
	mu.Lock()
	force412 = true
	mu.Unlock()
	v.form.name = "Conflict"
	v.submit()
	settle()
	if v.form.open || v.form.secret != "" || len(v.form.override) != 0 || len(v.form.keyView.originals) != 0 {
		t.Fatalf("412 conflict did not wipe account form credentials: open=%v secret=%q override=%v originals=%v", v.form.open, v.form.secret, v.form.override, v.form.keyView.originals)
	}
}

func TestNewProviderAddressEditKeepsSecretsWhileExistingClears(t *testing.T) {
	v, tt := fixtureView(1024, 760, false)
	v.page, v.detail, v.loaded = Accounts, true, true
	v.data = fixtureData()
	v.data.Protocols = []client.ProtocolChoice{{ID: "openai", Name: "OpenAI", Base: "https://api.openai.com/v1"}}

	// New provider (f.id == ""): editing Address keeps secret/override.
	v.accountForm(nil)
	v.form.address = "https://a.example/v1"
	v.form.secret = "sk-new-1"
	v.form.override = []string{"sk-new-2"}
	tt.Frame()
	node, ok := tt.AccessByRole(ui.RoleTextField, v.t("Address"))
	if !ok {
		t.Fatal("missing Address field")
	}
	tt.ClickAt(node.Bounds.X+node.Bounds.W-4, node.Bounds.Y+node.Bounds.H/2)
	tt.Type("2")
	tt.Frame()
	if v.form.secret != "sk-new-1" || len(v.form.override) != 1 || v.form.override[0] != "sk-new-2" {
		t.Fatalf("editing Address on new provider cleared secrets: secret=%q override=%v", v.form.secret, v.form.override)
	}

	// Existing provider (f.id != ""): editing Address clears revealed secrets for safety.
	var existing protocol.AccountView
	existing.ID, existing.Name, existing.Protocol, existing.AuthType, existing.APIBase = "p1", "Prod", "openai", "api_key", "https://a.example/v1"
	v.accountForm(&existing)
	v.form.secret = "sk-existing"
	v.form.keyView.originals = []string{"sk-existing"}
	tt.Frame()
	node, ok = tt.AccessByRole(ui.RoleTextField, v.t("Address"))
	if !ok {
		t.Fatal("missing Address field")
	}
	tt.ClickAt(node.Bounds.X+node.Bounds.W-4, node.Bounds.Y+node.Bounds.H/2)
	tt.Type("x")
	tt.Frame()
	if v.form.secret != "" || len(v.form.keyView.originals) != 0 {
		t.Fatalf("editing Address on existing provider retained secrets: secret=%q originals=%v", v.form.secret, v.form.keyView.originals)
	}
}

func TestGlobalParamsInvalidInputStaysOpenOnClose(t *testing.T) {
	v, _ := fixtureView(1024, 760, false)
	v.page, v.detail, v.loaded = Models, true, true
	v.data = fixtureData()
	v.paramsForm(nil)
	*v.form.values["temperature"] = "not-a-number"
	v.form.paramDirty = true

	// First close triggers validation, fails, keeps modal open with draft and error.
	v.closeEditor()
	if !v.form.open {
		t.Fatal("invalid global params modal closed silently instead of showing error")
	}
	if v.problem != v.t("BadNumber") || *v.form.values["temperature"] != "not-a-number" {
		t.Fatalf("unexpected state after invalid close: problem=%q val=%q", v.problem, *v.form.values["temperature"])
	}

	// Second close abandons invalid draft cleanly and does not leak problem onto main list.
	v.closeEditor()
	if v.form.open || v.problem != "" {
		t.Fatalf("second close did not cleanly close and clear form error: open=%v problem=%q", v.form.open, v.problem)
	}
}

func TestModelRefreshPreservesUnsavedCapabilitiesAndFiltersUnsupportedParams(t *testing.T) {
	v, _ := fixtureView(1024, 768, false)
	v.data = fixtureData()
	m := protocol.ModelView{
		Parameters:     []string{"max_tokens", "temperature", "thinking_level"},
		ParameterRules: map[string]protocol.ParameterRule{"thinking_level": {Choices: []string{"low", "high", "xhigh"}}},
	}
	m.ID, m.Name, m.UpstreamID = "m", "example", "example"
	v.openModelEditor(&m)

	// User makes unsaved capability + parameter edits.
	v.form.overrides.Input = []string{"text", "audio"}
	*v.form.values["max_tokens"] = "4096"
	*v.form.values["temperature"] = "0.7"
	*v.form.values["thinking_level"] = "xhigh"

	// Refreshed model drops "temperature" and removes "xhigh" from thinking_level choices.
	m.Parameters = []string{"max_tokens", "thinking_level"}
	m.ParameterRules = map[string]protocol.ParameterRule{"thinking_level": {Choices: []string{"low", "medium"}}}
	v.applyModelRefresh(&m)

	if len(v.form.overrides.Input) != 2 || v.form.overrides.Input[1] != "audio" {
		t.Fatalf("refresh discarded unsaved capability draft: %+v", v.form.overrides)
	}
	if _, exists := v.form.values["temperature"]; exists {
		t.Fatal("refresh re-inserted unsupported parameter temperature")
	}
	if got := *v.form.values["thinking_level"]; got != "" {
		t.Fatalf("refresh retained invalid thinking_level choice %q", got)
	}
	if got := *v.form.values["max_tokens"]; got != "4096" {
		t.Fatalf("refresh lost valid max_tokens draft: %q", got)
	}
}

func TestChooseSkillFileOutsideSettingsWorkAndCloseCancelsBusy(t *testing.T) {
	dir := t.TempDir()
	skillPath := filepath.Join(dir, "demo.md")
	if err := os.WriteFile(skillPath, []byte("---\nname: picked-skill\n---\n# Body\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Works even with v.store == nil (not gated on SettingsWork or Gateway connection).
	v, _ := fixtureView(1024, 760, false)
	done := make(chan struct{})
	v.Invalidate = func() {
		select {
		case <-done:
		default:
			close(done)
		}
	}
	v.form = formState{open: true, kind: "import", title: v.t("Import")}
	v.PickSkill = func(string) ([]string, error) { return []string{skillPath}, nil }
	v.chooseSkillFile()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("chooseSkillFile timed out")
	}
	if v.busy || v.form.name != "picked-skill" || !strings.Contains(v.form.details, "# Body") {
		t.Fatalf("chooseSkillFile did not populate import form: busy=%v name=%q details=%q", v.busy, v.form.name, v.form.details)
	}

	// Closing import modal while PickSkill is still open cancels busy cleanly.
	releasePick := make(chan struct{})
	v.form = formState{open: true, kind: "import", title: v.t("Import")}
	v.PickSkill = func(string) ([]string, error) {
		<-releasePick
		return []string{skillPath}, nil
	}
	v.chooseSkillFile()
	if !v.busy {
		t.Fatal("expected v.busy while PickSkill is open")
	}
	v.closeEditor()
	close(releasePick)
	if v.busy || v.form.open {
		t.Fatalf("closeEditor left v.busy=%v open=%v stuck after closing import modal", v.busy, v.form.open)
	}
}

func TestExecCommandTestErrorAnd401ResetTesting(t *testing.T) {
	var statusCode atomic.Int32
	statusCode.Store(http.StatusInternalServerError)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/info":
			_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "gw-ex", CanReadSettings: true, CanManageSettings: true})
		case "/v1/config/test-command-patterns":
			code := int(statusCode.Load())
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"error":{"code":"test_failed"}}`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	appStore := store.NewAppStore(context.Background(), nil, fakeLocalHost{url: srv.URL, token: "tok"})
	defer appStore.Close()
	if res := <-appStore.ConnectLocal(); res.Err != nil {
		t.Fatal(res.Err)
	}
	events := make(chan func(), 64)
	appStore.SetDispatch(func(fn func()) { events <- fn })

	v, tt := fixtureView(1024, 760, false)
	v.store = appStore
	v.Open()
	defer v.Close()
	v.page, v.detail, v.loaded = Tools, true, true
	v.data = fixtureData()
	v.execForm()
	v.form.tab = 1
	v.form.exec.testCommand = "ls"
	tt.Frame()

	// 1. 500 error resets d.testing and surfaces testErr.
	if err := tt.Click(v.t("ExecTestRun")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for v.busy && time.Now().Before(deadline) {
		select {
		case fn := <-events:
			fn()
		case <-time.After(10 * time.Millisecond):
		}
	}
	if v.form.exec == nil || v.form.exec.testing || v.form.exec.testErr == "" {
		t.Fatalf("exec error did not reset testing or populate testErr: %+v", v.form.exec)
	}

	// 2. 401 propagates to accessDenied and clears session.
	statusCode.Store(http.StatusUnauthorized)
	tt.Frame()
	if err := tt.Click(v.t("ExecTestRun")); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for v.busy && time.Now().Before(deadline) {
		select {
		case fn := <-events:
			fn()
		case <-time.After(10 * time.Millisecond):
		}
	}
	if v.loaded || v.canManage || v.problem != v.t("Forbidden") {
		t.Fatalf("401 from TestCommandPattern was swallowed: loaded=%v canManage=%v problem=%q", v.loaded, v.canManage, v.problem)
	}
}

func TestMCPOAuthWatchBusyTerminalManualPollAndOpenURLError(t *testing.T) {
	var mu sync.Mutex
	pollStatus := "pending"
	pollAuthURL := ""
	pollCount := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/v1/info":
			_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "gw-mcp", CanReadSettings: true, CanManageSettings: true})
		case "/v1/oauth/mcp/poll":
			pollCount++
			_ = json.NewEncoder(w).Encode(client.OAuthFlow{ID: "flow-1", Status: pollStatus, AuthURL: pollAuthURL})
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	appStore := store.NewAppStore(context.Background(), nil, fakeLocalHost{url: srv.URL, token: "tok"})
	defer appStore.Close()
	if res := <-appStore.ConnectLocal(); res.Err != nil {
		t.Fatal(res.Err)
	}
	events := make(chan func(), 128)
	appStore.SetDispatch(func(fn func()) { events <- fn })

	v := New(appStore, nil)
	v.Open()
	defer v.Close()
	v.page, v.detail, v.loaded, v.toolsTab = Tools, true, true, 1
	v.data = fixtureData()

	openedURLs := 0
	v.OpenURL = func(string) error {
		openedURLs++
		return errors.New("browser unavailable")
	}

	// 1. Manual poll receiving pending && AuthURL == "" must NOT block v.busy or open browser.
	v.mcpLogin = "demo"
	v.mcpFlow = client.OAuthFlow{ID: "flow-1", Status: "pending"}
	v.mcpCallback = "http://127.0.0.1:4321/callback?code=1&state=2"
	v.mcpAuthorize("demo", "poll")
	deadline := time.Now().Add(2 * time.Second)
	for v.busy && time.Now().Before(deadline) {
		select {
		case fn := <-events:
			fn()
		case <-time.After(10 * time.Millisecond):
		}
	}
	if v.busy {
		t.Fatal("manual poll stayed busy waiting in loop on pending && empty AuthURL")
	}
	if openedURLs != 0 {
		t.Fatalf("manual poll must not auto-open browser, opened %d times", openedURLs)
	}

	// 2. watchMCPLogin receiving terminal "success" while v.busy == true MUST converge immediately and queue refresh.
	v.busy = true
	mu.Lock()
	pollStatus = "success"
	mu.Unlock()
	deadline = time.Now().Add(3 * time.Second)
	for v.mcpLogin != "" && time.Now().Before(deadline) {
		select {
		case fn := <-events:
			fn()
		case <-time.After(10 * time.Millisecond):
		}
	}
	if v.mcpLogin != "" || v.mcpStop != nil || !v.refreshAfterEdit || v.notice != v.t("Saved") {
		t.Fatalf("watchMCPLogin failed to converge terminal state while busy: login=%q stop=%v refresh=%v notice=%q", v.mcpLogin, v.mcpStop != nil, v.refreshAfterEdit, v.notice)
	}
	v.busy = false

	// 3. OpenURL async error surfaces to v.problem.
	v.problem = ""
	v.openMCPLogin("https://example.com/auth")
	deadline = time.Now().Add(2 * time.Second)
	for v.problem == "" && time.Now().Before(deadline) {
		select {
		case fn := <-events:
			fn()
		case <-time.After(10 * time.Millisecond):
		}
	}
	if v.problem != v.t("Failed") {
		t.Fatalf("OpenURL failure was not surfaced to user: problem=%q", v.problem)
	}
}

func TestToolsFilterClickDoesNotCollapseCategoryAndDeferredTabSwitch(t *testing.T) {
	v, tt := fixtureView(1160, 760, false)
	v.page, v.toolsTab, v.detail, v.loaded = Tools, 0, true, true
	v.data = fixtureData()
	v.data.Tools = []client.BuiltinTool{
		{Name: "read_file", Description: "Read files", Category: "filesystem", Status: "enabled"},
		{Name: "web_search", Description: "Search web", Category: "web", Status: "enabled"},
	}
	v.data.MCP.Enabled = true
	v.data.MCP.Servers = []client.MCPServer{{Name: "demo-mcp", Transport: "http", Status: "connected", Enabled: true}}
	tt.Frame()

	// While filtered, clicking category header must NOT write to v.closedToolCats.
	v.filter = "read_file"
	tt.Frame()
	if err := tt.Click(v.t("ToolCatFilesystem")); err != nil {
		t.Fatalf("click category header while filtered: %v", err)
	}
	tt.Frame()
	v.filter = ""
	tt.Frame()
	if v.closedToolCats["filesystem"] || !tt.HasText("read_file") {
		t.Fatalf("clicking category header while filtered collapsed it when returning to All: closed=%v", v.closedToolCats)
	}

	// Switching to MCP tab inside ui.List row 0 defers cleanly and shows MCP server on next frame.
	if err := tt.Click(v.t("MCP")); err != nil {
		t.Fatalf("click MCP segment: %v", err)
	}
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if v.toolsTab != 1 || !tt.HasText("demo-mcp") {
		t.Fatalf("deferred tools tab switch failed: tab=%d texts=%v", v.toolsTab, tt.Texts())
	}
}

func TestSlashShortcutDoesNotHijackMCPCallbackAndCmdFExpandsCollapsedSidebar(t *testing.T) {
	v, tt := fixtureView(1160, 760, false)
	v.page, v.toolsTab, v.detail, v.loaded = Tools, 1, true, true
	v.data = fixtureData()
	v.mcpLogin = "demo"
	v.mcpManual = true
	v.mcpFlow = client.OAuthFlow{ID: "f1", AuthURL: "https://example.com/auth"}
	tt.Frame()

	// Focus MCPCallback and press KeySlash + type URL — "/" must NOT steal focus to search!
	node, ok := tt.AccessByRole(ui.RoleTextField, v.t("MCPCallback"))
	if !ok {
		t.Fatal("missing MCPCallback input")
	}
	tt.ClickAt(node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2)
	tt.Frame()
	tt.Type("http:")
	tt.Key(0, ui.KeySlash)
	tt.Type("//127.0.0.1/callback")
	tt.Frame()
	if v.mcpCallback != "http://127.0.0.1/callback" || v.query != "" {
		t.Fatalf("slash shortcut hijacked MCPCallback: callback=%q query=%q", v.mcpCallback, v.query)
	}

	// Collapse sidebar on desktop, press Cmd+F -> sidebar expands and search gains focus when mounted.
	tt.ClickAt(900, 300) // blur text input
	tt.Frame()
	v.sidebarCollapsed = true
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if tt.HasText(v.t("Search")) {
		t.Fatal("sidebar did not collapse")
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if v.sidebarCollapsed {
		t.Fatal("Cmd+F did not expand collapsed sidebar")
	}
	tt.Type("Voice")
	tt.Frame()
	if v.query != "Voice" {
		t.Fatalf("Cmd+F from collapsed sidebar did not focus search on mount: query=%q", v.query)
	}
}

func TestWriteReloadImmediatelyInvalidatesAndStatusErrorMappings(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/info":
			_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "gw-inv", CanReadSettings: true, CanManageSettings: true})
		case "/v1/config":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		case "/v1/skills":
			// Delay reload so we can observe Invalidate immediately after write finishes.
			time.Sleep(150 * time.Millisecond)
			w.Header().Set("ETag", "e2")
			_, _ = w.Write([]byte(`[]`))
		default:
			w.Header().Set("ETag", "e1")
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	appStore := store.NewAppStore(context.Background(), nil, fakeLocalHost{url: srv.URL, token: "tok"})
	defer appStore.Close()
	if res := <-appStore.ConnectLocal(); res.Err != nil {
		t.Fatal(res.Err)
	}
	events := make(chan func(), 64)
	appStore.SetDispatch(func(fn func()) { events <- fn })

	v := New(appStore, nil)
	v.Open()
	defer v.Close()
	v.page, v.detail, v.loaded = Skills, true, true
	v.data = fixtureData()
	v.form = formState{open: true, kind: "import"}

	var invalidations atomic.Int32
	v.Invalidate = func() { invalidations.Add(1) }

	v.patch(map[string]any{"tools": map[string]any{"find_skills": map[string]bool{"enabled": true}}})
	// Process ONLY the first completion (the write that closes form and kicks off v.reload()).
	select {
	case fn := <-events:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("write completion timed out")
	}
	if v.form.open {
		t.Fatal("write did not close form")
	}
	if invalidations.Load() == 0 {
		t.Fatal("write + v.reload() skipped v.refreshUI() because reload bumped v.generation")
	}

	// Verify new API error code mappings use existing localized messages.
	for _, tc := range []struct {
		code string
		want string
	}{
		{"invalid_web_search_proxy", v.t("Failed") + " · " + v.t("ProxyURL")},
		{"invalid_callback_url", v.t("Failed") + " · " + v.t("MCPCallback")},
		{"flow_expired", v.t("MCPAuthFailed")},
		{"login_in_progress", v.t("Login") + " · " + v.t("Wait")},
	} {
		if got := v.statusError(&client.APIError{Status: 400, Code: tc.code}); got != tc.want {
			t.Errorf("statusError(%q) = %q, want %q", tc.code, got, tc.want)
		}
	}
}

type asyncLoginDesktop struct {
	mu      sync.Mutex
	enabled bool
	setCh   chan bool
}

func (*asyncLoginDesktop) TrayAvailable() bool { return false }
func (*asyncLoginDesktop) SetCloseToTray(bool) {}
func (d *asyncLoginDesktop) OpenAtLogin() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.enabled
}
func (d *asyncLoginDesktop) SetOpenAtLogin(v bool) error {
	d.mu.Lock()
	d.enabled = v
	d.mu.Unlock()
	if d.setCh != nil {
		d.setCh <- v
	}
	return nil
}

func TestLocalLoginUsesDispatcherAsync(t *testing.T) {
	appStore := store.NewAppStore(context.Background(), nil, nil)
	defer appStore.Close()
	events := make(chan func(), 32)
	appStore.SetDispatch(func(fn func()) { events <- fn })

	desktop := &asyncLoginDesktop{enabled: true, setCh: make(chan bool, 4)}
	v := New(appStore, nil)
	v.Desktop = desktop
	v.LoginAvailable = true
	var invalidations atomic.Int32
	v.Invalidate = func() { invalidations.Add(1) }
	v.Open()
	defer v.Close()

	// RefreshLogin runs off-thread and dispatches state update onto UI thread.
	v.RefreshLogin()
	select {
	case fn := <-events:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("RefreshLogin did not dispatch back to UI thread")
	}
	if !v.openAtLogin || invalidations.Load() == 0 {
		t.Fatalf("RefreshLogin failed to update UI: openAtLogin=%v invalidations=%d", v.openAtLogin, invalidations.Load())
	}

	// Clicking Startup switch runs SetOpenAtLogin off-thread and updates via Dispatcher.
	tt := ui.NewTester(func(c *ui.Context) {
		th, p := theme.Build(false)
		ui.Themed(c, th).Fill().Children(func() { v.Render(c, p, false, false, func() {}) })
	}, 1160, 760)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	sw, ok := tt.AccessByRole(ui.RoleSwitch, v.t("Startup"))
	if !ok {
		t.Fatal("missing Startup switch")
	}
	tt.ClickAt(sw.Bounds.X+10, sw.Bounds.Y+10)
	tt.Frame()
	if !v.loginBusy {
		t.Fatal("expected loginBusy while SetOpenAtLogin is in flight")
	}
	select {
	case val := <-desktop.setCh:
		if val {
			t.Fatal("expected SetOpenAtLogin(false)")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SetOpenAtLogin did not run")
	}
	select {
	case fn := <-events:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("SetOpenAtLogin completion did not dispatch back")
	}
	if v.loginBusy || v.openAtLogin {
		t.Fatalf("SetOpenAtLogin did not finish cleanly: busy=%v openAtLogin=%v", v.loginBusy, v.openAtLogin)
	}
}
