package onboarding

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/host"
	"github.com/sipeed/picoclaw/app/internal/preferences"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type fakeConnector struct {
	available bool
	endpoint  string
	token     string
	err       error
}

func (f fakeConnector) LocalAvailable() bool { return f.available }
func (f fakeConnector) ConnectLocal(context.Context, string) (*client.GatewayClient, error) {
	if f.err != nil {
		return nil, f.err
	}
	return client.New(f.endpoint, f.token)
}

type fakeScanner struct {
	closed bool
}

func (s *fakeScanner) Preview() ui.NativeWebView { return nil }
func (s *fakeScanner) Close()                    { s.closed = true }

type memorySecrets struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (m *memorySecrets) Get(key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if b, ok := m.data[key]; ok {
		return append([]byte(nil), b...), nil
	}
	return nil, store.ErrSecretNotFound
}
func (m *memorySecrets) Set(key string, val []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		m.data = map[string][]byte{}
	}
	m.data[key] = append([]byte(nil), val...)
	return nil
}
func (m *memorySecrets) Delete(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, key)
	return nil
}

func newMockGatewayServer(t *testing.T, needsModel bool) (*httptest.Server, *mockGatewayState) {
	t.Helper()
	st := &mockGatewayState{
		needsModel: needsModel,
		etag:       `"v1"`,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/info", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		nm := st.needsModel
		st.mu.Unlock()
		_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{
			GatewayID:         "gw-test",
			OwnerName:         "Test Gateway",
			CanReadSettings:   true,
			CanManageSettings: true,
			NeedsModel:        nm,
		})
	})
	mux.HandleFunc("POST /v1/pairing/exchange", func(w http.ResponseWriter, r *http.Request) {
		var req protocol.PairingRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Code != "PAIR-1234" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		st.mu.Lock()
		st.pairedCount++
		nm := st.needsModel
		st.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(protocol.PairingResult{
			DeviceID: "dev-1",
			Token:    "tok-1",
			GatewayInfo: protocol.GatewayInfo{
				GatewayID:         "gw-remote",
				OwnerName:         "Remote Host",
				CanReadSettings:   true,
				CanManageSettings: true,
				NeedsModel:        nm,
			},
		})
	})
	mux.HandleFunc("GET /v1/auth/me", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.Device{ID: "dev-1", Scopes: []string{"admin"}})
	})
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		defer st.mu.Unlock()
		w.Header().Set("ETag", st.etag)
		cfg, _ := json.Marshal(map[string]any{
			"model_registry": map[string]any{"global_params": map[string]any{}},
			"agents": map[string]any{
				"defaults": map[string]any{
					"model_name":      st.defaultModel,
					"model_fallbacks": []string{},
					"auxiliary":       map[string]any{},
				},
			},
			"tools": map[string]any{},
		})
		_ = json.NewEncoder(w).Encode(protocol.ConfigEnvelope{Config: cfg})
	})
	mux.HandleFunc("GET /v1/providers", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		defer st.mu.Unlock()
		w.Header().Set("ETag", st.etag)
		_ = json.NewEncoder(w).Encode(st.accounts)
	})
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		defer st.mu.Unlock()
		w.Header().Set("ETag", st.etag)
		_ = json.NewEncoder(w).Encode(st.models)
	})
	mux.HandleFunc("GET /v1/model-protocols", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		defer st.mu.Unlock()
		w.Header().Set("ETag", st.etag)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"secure_storage": true,
			"protocols": []client.ProtocolChoice{
				{ID: "deepseek", Name: "DeepSeek", Base: "https://api.deepseek.com/v1"},
				{ID: "openai", Name: "OpenAI", Base: "https://api.openai.com/v1"},
				{ID: "ollama", Name: "Ollama", Base: "http://127.0.0.1:11434/v1"},
			},
		})
	})
	mux.HandleFunc("POST /v1/providers", func(w http.ResponseWriter, r *http.Request) {
		var in protocol.AccountInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		st.createdAccount = in
		id := "prov-1"
		acct := protocol.AccountView{Configured: true, CanFetch: true}
		acct.ID = id
		if in.Name != nil {
			acct.Name = *in.Name
		}
		if in.Protocol != nil {
			acct.Protocol = *in.Protocol
		}
		if in.APIBase != nil {
			acct.APIBase = *in.APIBase
		}
		if in.AuthType != nil {
			acct.AuthType = *in.AuthType
		}
		st.accounts = append(st.accounts, acct)
		st.etag = `"v2"`
		w.Header().Set("ETag", st.etag)
		_ = json.NewEncoder(w).Encode(protocol.ConfigEnvelope{})
	})
	mux.HandleFunc("PATCH /v1/providers/{pid}", func(w http.ResponseWriter, r *http.Request) {
		var in protocol.AccountInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		st.createdAccount = in
		for i := range st.accounts {
			if st.accounts[i].ID == r.PathValue("pid") {
				if in.APIBase != nil {
					st.accounts[i].APIBase = *in.APIBase
				}
			}
		}
		st.etag = `"v2b"`
		w.Header().Set("ETag", st.etag)
		_ = json.NewEncoder(w).Encode(protocol.ConfigEnvelope{})
	})
	mux.HandleFunc("POST /v1/providers/{pid}/refresh", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		defer st.mu.Unlock()
		st.refreshedCount++
		m1 := protocol.ModelView{Eligible: []string{"chat"}}
		m1.ID = "mod-fetched-1"
		m1.ProviderID = r.PathValue("pid")
		m1.UpstreamID = "deepseek-chat"
		m1.Name = "DeepSeek Chat"
		m2 := protocol.ModelView{Eligible: []string{"chat"}}
		m2.ID = "mod-fetched-2"
		m2.ProviderID = r.PathValue("pid")
		m2.UpstreamID = "deepseek-reasoner"
		m2.Name = "DeepSeek Reasoner"
		st.models = []protocol.ModelView{m1, m2}
		st.etag = `"v3"`
		w.Header().Set("ETag", st.etag)
		_ = json.NewEncoder(w).Encode(protocol.ConfigEnvelope{})
	})
	mux.HandleFunc("POST /v1/providers/{pid}/models", func(w http.ResponseWriter, r *http.Request) {
		var in protocol.RegistryModelInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		m := protocol.ModelView{}
		m.ID = "mod-1"
		m.ProviderID = r.PathValue("pid")
		m.UpstreamID = in.UpstreamID
		if in.Name != nil {
			m.Name = *in.Name
		}
		st.models = append(st.models, m)
		st.etag = `"v3"`
		w.Header().Set("ETag", st.etag)
		_ = json.NewEncoder(w).Encode(protocol.ConfigEnvelope{})
	})
	mux.HandleFunc("PATCH /v1/models/by-id/{mid}", func(w http.ResponseWriter, r *http.Request) {
		var in protocol.RegistryModelInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		st.patchedModel = in
		for i := range st.models {
			if st.models[i].ID == r.PathValue("mid") {
				if in.Enabled != nil {
					st.models[i].Enabled = *in.Enabled
				}
				st.models[i].Eligible = []string{"chat"}
			}
		}
		st.etag = `"v4"`
		w.Header().Set("ETag", st.etag)
		_ = json.NewEncoder(w).Encode(protocol.ConfigEnvelope{})
	})
	mux.HandleFunc("PUT /v1/models/default-chain", func(w http.ResponseWriter, r *http.Request) {
		var chain client.DefaultChain
		if err := json.NewDecoder(r.Body).Decode(&chain); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		st.defaultModel = chain.DefaultModel
		st.needsModel = chain.DefaultModel == ""
		st.etag = `"v5"`
		w.Header().Set("ETag", st.etag)
		_ = json.NewEncoder(w).Encode(protocol.ConfigEnvelope{})
	})
	mux.HandleFunc("GET /v1/providers/{pid}/impact", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		defer st.mu.Unlock()
		w.Header().Set("ETag", st.etag)
		_ = json.NewEncoder(w).Encode(protocol.ModelImpact{PreviewID: "prev-" + r.PathValue("pid")})
	})
	mux.HandleFunc("DELETE /v1/providers/{pid}", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		defer st.mu.Unlock()
		pid := r.PathValue("pid")
		st.deletedProviders = append(st.deletedProviders, pid)
		filtered := st.accounts[:0]
		for _, a := range st.accounts {
			if a.ID != pid {
				filtered = append(filtered, a)
			}
		}
		st.accounts = filtered
		st.etag = `"v-del"`
		w.Header().Set("ETag", st.etag)
		_ = json.NewEncoder(w).Encode(protocol.ConfigEnvelope{})
	})
	mux.HandleFunc("POST /v1/oauth/login", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		defer st.mu.Unlock()
		w.Header().Set("ETag", st.etag)
		_ = json.NewEncoder(w).Encode(client.OAuthFlow{
			ID:       "flow-1",
			Status:   "pending",
			UserCode: "ABCD-EFGH",
			AuthURL:  "https://auth.example.com/device",
		})
	})
	mux.HandleFunc("GET /v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]protocol.SessionSummary{})
	})
	mux.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, st
}

type mockGatewayState struct {
	mu             sync.Mutex
	needsModel     bool
	etag           string
	pairedCount    int
	refreshedCount int
	accounts       []protocol.AccountView
	models         []protocol.ModelView
	createdAccount   protocol.AccountInput
	patchedModel     protocol.RegistryModelInput
	defaultModel     string
	deletedProviders []string
}

func newTestHarness(t *testing.T, srv *httptest.Server, mobile bool, w, h int) (*View, *preferences.Preferences, *store.AppStore, *ui.Tester, chan func()) {
	t.Helper()
	queue := make(chan func(), 64)
	post := func(fn func()) { queue <- fn }
	prefs := preferences.Open(filepath.Join(t.TempDir(), "prefs.json"), post)
	t.Cleanup(prefs.Close)

	reg := store.NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), &memorySecrets{})
	conn := fakeConnector{available: !mobile, endpoint: srv.URL, token: "local-tok"}
	appStore := store.NewAppStore(context.Background(), reg, conn)
	appStore.Dispatch = post
	t.Cleanup(appStore.Close)

	view := New(appStore, prefs, mobile)
	appStore.Notify = func(store.Change) { view.Sync(appStore.Snapshot()) }

	tt := ui.NewTester(func(c *ui.Context) {
		dark := prefs.Value.Appearance == "dark"
		th, pal := theme.BuildAccent(dark, prefs.Value.Accent)
		ui.Themed(c, th).Fill().Children(func() {
			if view.Active() {
				view.View(c, pal, float32(w) < theme.NarrowWidth || mobile)
			}
		})
	}, w, h)
	tt.SetLocale("en")
	return view, prefs, appStore, tt, queue
}

func drainQueue(t *testing.T, queue chan func(), cond func() bool) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for !cond() {
		select {
		case fn := <-queue:
			fn()
		case <-deadline:
			t.Fatal("timed out waiting for async onboarding action")
		}
	}
	for len(queue) > 0 {
		(<-queue)()
	}
}

func TestParsePairLink(t *testing.T) {
	endpoint, code, ok := ParsePairLink("picobot://pair?endpoint=https://gw.local:18790&code=ABCD-1234")
	if !ok || endpoint != "https://gw.local:18790" || code != "ABCD-1234" {
		t.Fatalf("unexpected parse: ok=%v endpoint=%q code=%q", ok, endpoint, code)
	}
	endpoint, code, ok = ParsePairLink("picobot://pair?host=192.168.1.10:18790&c=XYZ")
	if !ok || endpoint != "http://192.168.1.10:18790" || code != "XYZ" {
		t.Fatalf("unexpected host/c parse: ok=%v endpoint=%q code=%q", ok, endpoint, code)
	}
	if _, _, ok := ParsePairLink("https://example.com/pair?code=1"); ok {
		t.Fatal("non-picobot scheme should fail")
	}
	if _, _, ok := ParsePairLink("picobot://pair?endpoint=http://a"); ok {
		t.Fatal("missing code should fail")
	}
}

func TestDesktopOnboardingFlowAndMinWindow(t *testing.T) {
	srv, _ := newMockGatewayServer(t, true)
	view, prefs, _, tt, queue := newTestHarness(t, srv, false, 760, 530)

	completed := false
	view.OnComplete = func() { completed = true }
	view.Open()
	tt.Frame()

	// Welcome page: no slogan, language toggle works.
	if _, ok := tt.Find("Local-first"); ok {
		t.Fatal("welcome page should not display removed slogan")
	}
	if _, ok := tt.Find("Get Started"); !ok {
		t.Fatal("welcome CTA not found")
	}
	tt.Click("English")
	tt.Frame()
	if prefs.Value.Locale != "zh-Hans" {
		t.Fatalf("expected locale switch to zh-Hans, got %q", prefs.Value.Locale)
	}
	tt.SetLocale("en")
	next := prefs.Value
	next.Locale = "en"
	prefs.Set(next)
	tt.Frame()

	// Step 1: Welcome -> Gateway (Desktop local + remote options).
	tt.Click("Get Started")
	tt.Advance(250 * time.Millisecond)
	if view.Step() != StepGateway {
		t.Fatalf("expected StepGateway, got %v", view.Step())
	}
	if _, ok := tt.Find("This Computer"); !ok {
		t.Fatal("desktop local gateway card missing")
	}
	if _, ok := tt.Find("Remote Host"); !ok {
		t.Fatal("desktop remote gateway card missing")
	}

	// Select Continue on local gateway -> moves to StepAppearance while connecting in background.
	tt.Click("Continue")
	tt.Advance(250 * time.Millisecond)
	if view.Step() != StepAppearance {
		t.Fatalf("expected StepAppearance, got %v", view.Step())
	}
	drainQueue(t, queue, func() bool { return view.gateway.Available() })
	tt.Frame()

	// Verify removed background gateway capsule is absent.
	if _, ok := tt.Find("Local Gateway ready in background"); ok {
		t.Fatal("background gateway status capsule should not appear")
	}

	// Step 2: Appearance live switches.
	tt.Click("Dark")
	tt.Frame()
	if prefs.Value.Appearance != "dark" {
		t.Fatalf("expected dark appearance, got %q", prefs.Value.Appearance)
	}
	tt.Click("Teal")
	tt.Frame()
	if prefs.Value.Accent != 2 {
		t.Fatalf("expected teal accent (2), got %d", prefs.Value.Accent)
	}

	// Step 2 -> Step 3: Model setup (since mock gateway needs a model).
	tt.Click("Continue")
	tt.Advance(250 * time.Millisecond)
	if view.Step() != StepModel {
		t.Fatalf("expected StepModel, got %v", view.Step())
	}
	drainQueue(t, queue, func() bool { return !view.modelBusy })
	tt.Frame()

	// Skip model setup for later -> finishes onboarding cleanly.
	tt.Click("Set up later in Settings")
	tt.Frame()
	if !completed || view.Active() || !prefs.Value.OnboardingCompleted {
		t.Fatalf("expected onboarding completed: completed=%v active=%v pref=%v", completed, view.Active(), prefs.Value.OnboardingCompleted)
	}
	if tt.FramePending() {
		t.Fatal("view should settle after completing onboarding")
	}
}

func TestAutoSkipsModelWhenGatewayHasDefault(t *testing.T) {
	srv, _ := newMockGatewayServer(t, false)
	view, prefs, _, tt, queue := newTestHarness(t, srv, false, 1160, 760)
	completed := false
	view.OnComplete = func() { completed = true }
	view.Open()
	tt.Frame()

	tt.Click("Get Started")
	tt.Advance(250 * time.Millisecond)
	tt.Click("Continue")
	tt.Advance(250 * time.Millisecond)
	drainQueue(t, queue, func() bool { return view.gateway.Available() && !view.connecting })
	tt.Frame()

	// Clicking Continue on Appearance skips StepModel because NeedsModel == false.
	tt.Click("Continue")
	tt.Frame()
	if !completed || view.Active() || !prefs.Value.OnboardingCompleted {
		t.Fatalf("expected auto-skip to completion: completed=%v active=%v pref=%v", completed, view.Active(), prefs.Value.OnboardingCompleted)
	}
}

func TestMobileQRScanOnlyOnboarding(t *testing.T) {
	srv, st := newMockGatewayServer(t, false)
	view, prefs, _, tt, queue := newTestHarness(t, srv, true, 390, 844)

	var deliveredCallback func(string)
	var scanner *fakeScanner
	view.StartQRScanner = func(onPairLink func(string)) (host.QRScanner, error) {
		deliveredCallback = onPairLink
		scanner = &fakeScanner{}
		return scanner, nil
	}
	completed := false
	view.OnComplete = func() { completed = true }
	view.Open()
	tt.Frame()

	tt.Click("Get Started")
	tt.Advance(250 * time.Millisecond)
	if view.Step() != StepGateway {
		t.Fatalf("expected StepGateway, got %v", view.Step())
	}
	if _, ok := tt.Find("This Computer"); ok {
		t.Fatal("mobile should not show desktop local gateway option")
	}
	if _, ok := tt.Find("Pairing Code"); ok {
		t.Fatal("mobile should only show QR scanning, not manual pairing inputs")
	}
	if deliveredCallback == nil || scanner == nil {
		t.Fatal("mobile gateway step should automatically start QR scanner")
	}

	// Simulate scanning a valid picobot://pair QR link.
	deliveredCallback("picobot://pair?endpoint=" + srv.URL + "&code=PAIR-1234")
	drainQueue(t, queue, func() bool { return view.Step() == StepAppearance })
	tt.Frame()

	if !scanner.closed {
		t.Fatal("QR scanner should close after scanning a code")
	}
	st.mu.Lock()
	paired := st.pairedCount
	st.mu.Unlock()
	if paired != 1 {
		t.Fatalf("expected 1 pairing exchange, got %d", paired)
	}

	// Remote gateway already has a default model -> Continue on Appearance finishes onboarding.
	tt.Click("Continue")
	tt.Frame()
	if !completed || !prefs.Value.OnboardingCompleted {
		t.Fatalf("expected mobile onboarding to finish: completed=%v pref=%v", completed, prefs.Value.OnboardingCompleted)
	}
}

func TestMobileQRScannerFailureShowsError(t *testing.T) {
	srv, _ := newMockGatewayServer(t, true)
	view, _, _, tt, _ := newTestHarness(t, srv, true, 390, 844)
	view.StartQRScanner = func(func(string)) (host.QRScanner, error) {
		return nil, errors.New("camera permission denied")
	}
	view.Open()
	tt.Frame()
	tt.Click("Get Started")
	tt.Advance(250 * time.Millisecond)
	if !tt.HasText("Camera is unavailable") {
		t.Fatal("expected camera error banner when StartQRScanner fails")
	}
}

func TestModelSetupSavesProviderAndDefault(t *testing.T) {
	srv, st := newMockGatewayServer(t, true)
	view, prefs, _, tt, queue := newTestHarness(t, srv, false, 1160, 760)
	completed := false
	view.OnComplete = func() { completed = true }
	view.Open()
	tt.Frame()

	tt.Click("Get Started")
	tt.Advance(250 * time.Millisecond)
	tt.Click("Continue")
	tt.Advance(250 * time.Millisecond)
	drainQueue(t, queue, func() bool { return view.gateway.Available() })
	tt.Frame()

	tt.Click("Continue")
	tt.Advance(250 * time.Millisecond)
	drainQueue(t, queue, func() bool { return !view.modelBusy })
	tt.Frame()

	// Verify API Base URL is always visible and editable, and removed hints are absent.
	if _, ok := tt.AccessByRole(ui.RoleTextField, "API Base URL"); !ok {
		t.Fatal("API Base URL field must be visible for every provider")
	}
	if tt.HasText("Encrypted on Gateway") {
		t.Fatal("removed encryption hint should not be shown")
	}
	if view.modelInput != "" {
		t.Fatalf("model ID must not be hardcoded, got %q", view.modelInput)
	}

	// Fill API key for DeepSeek preset, then fetch real models from /models.
	keyField, ok := tt.AccessByRole(ui.RoleTextField, "API Key")
	if !ok {
		t.Fatal("API Key text field not found")
	}
	tt.ClickAt(keyField.Bounds.X+keyField.Bounds.W/2, keyField.Bounds.Y+keyField.Bounds.H/2)
	tt.Type("sk-test-123456")
	tt.Frame()

	// Attempting to finish before fetching models prompts to fetch /models first.
	tt.Click("Finish & Start Chat")
	tt.Frame()
	if !tt.HasText("Fetch available models from /models first.") {
		t.Fatal("expected prompt to fetch models before finishing")
	}

	tt.Click("Fetch Models")
	drainQueue(t, queue, func() bool { return !view.fetchingModels && len(view.fetchedModels) > 0 })
	tt.Frame()

	if len(view.fetchedModels) != 2 || view.selectedModel != "mod-fetched-1" {
		t.Fatalf("expected 2 fetched models from /models, got %+v selected=%q", view.fetchedModels, view.selectedModel)
	}

	tt.Click("Finish & Start Chat")
	drainQueue(t, queue, func() bool { return completed })
	tt.Frame()

	st.mu.Lock()
	defer st.mu.Unlock()
	if st.refreshedCount != 1 {
		t.Fatalf("expected /refresh (/models fetch) to be called once, got %d", st.refreshedCount)
	}
	if st.createdAccount.KeyAction != "replace" || len(st.createdAccount.APIKeys) != 1 || st.createdAccount.APIKeys[0] != "sk-test-123456" {
		t.Fatalf("unexpected account creation payload: %+v", st.createdAccount)
	}
	if st.patchedModel.Enabled == nil || !*st.patchedModel.Enabled {
		t.Fatalf("expected model to be enabled: %+v", st.patchedModel)
	}
	if st.defaultModel != "mod-fetched-1" {
		t.Fatalf("expected default model mod-fetched-1, got %q", st.defaultModel)
	}
	if view.apiKey != "" {
		t.Fatal("API key must be cleared from memory after completion")
	}
	if !prefs.Value.OnboardingCompleted {
		t.Fatal("expected OnboardingCompleted to be persisted")
	}
	if strings.TrimSpace(view.modelErr) != "" {
		t.Fatalf("unexpected model error: %q", view.modelErr)
	}
}

func TestOAuthPendingBlockedAndCustomBaseURLRespected(t *testing.T) {
	srv, st := newMockGatewayServer(t, true)
	view, _, _, tt, queue := newTestHarness(t, srv, false, 1160, 760)
	view.Open()
	tt.Frame()

	tt.Click("Get Started")
	tt.Advance(250 * time.Millisecond)
	tt.Click("Continue")
	tt.Advance(250 * time.Millisecond)
	drainQueue(t, queue, func() bool { return view.gateway.Available() })
	tt.Frame()
	tt.Click("Continue")
	tt.Advance(250 * time.Millisecond)
	drainQueue(t, queue, func() bool { return !view.modelBusy })
	tt.Frame()

	// Switch to OpenAI preset, switch to OAuth, and customize Base URL.
	tt.Click("OpenAI")
	tt.Frame()
	view.baseURL = "https://relay.example.com/v1"
	view.authMode = "oauth"
	view.modelInput = "gpt-5"
	tt.Frame()

	if err := tt.Click("Open Sign-in Page"); err != nil {
		t.Fatalf("click Open Sign-in Page: %v (texts=%v)", err, tt.Texts())
	}
	drainQueue(t, queue, func() bool { return !view.modelBusy && view.oauthFlow.ID != "" })
	tt.Frame()

	st.mu.Lock()
	gotBase := ""
	if st.createdAccount.APIBase != nil {
		gotBase = *st.createdAccount.APIBase
	}
	st.mu.Unlock()
	if gotBase != "https://relay.example.com/v1" {
		t.Fatalf("startOAuth base URL = %q, want https://relay.example.com/v1", gotBase)
	}

	// OAuth is still pending (oauthReady == false): saving must be blocked!
	tt.Click("Finish & Start Chat")
	tt.Frame()
	if !view.Active() || view.modelErr == "" {
		t.Fatalf("expected pending OAuth to block saving: active=%v err=%q", view.Active(), view.modelErr)
	}

	// Switching preset must clean up the uncommitted temporary provider.
	tt.Click("DeepSeek")
	tt.Frame()
	drainQueue(t, queue, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return len(st.deletedProviders) == 1
	})
	st.mu.Lock()
	deleted := append([]string(nil), st.deletedProviders...)
	st.mu.Unlock()
	if len(deleted) != 1 || deleted[0] != "prov-1" {
		t.Fatalf("expected uncommitted provider prov-1 to be deleted on preset switch, got %v", deleted)
	}
}

func TestMobileQRScannerStaleCallbackAndStartingLabel(t *testing.T) {
	srv, st := newMockGatewayServer(t, false)
	view, _, _, tt, queue := newTestHarness(t, srv, true, 390, 844)

	var firstCallback func(string)
	view.StartQRScanner = func(onPairLink func(string)) (host.QRScanner, error) {
		if firstCallback == nil {
			firstCallback = onPairLink
		}
		return &fakeScanner{}, nil
	}
	view.Open()
	tt.Frame()

	tt.Click("Get Started")
	tt.Advance(250 * time.Millisecond)
	if !tt.HasText("Starting camera") {
		t.Fatalf("expected Starting camera status when scanner preview is nil, got texts=%v", tt.Texts())
	}

	// Leave StepGateway -> late QR callback from the stopped scanner must be ignored.
	view.goStep(StepWelcome)
	tt.Frame()
	firstCallback("picobot://pair?endpoint=" + srv.URL + "&code=PAIR-1234")
	for len(queue) > 0 {
		(<-queue)()
	}
	st.mu.Lock()
	paired := st.pairedCount
	st.mu.Unlock()
	if paired != 0 || view.Step() != StepWelcome {
		t.Fatalf("stale QR callback after leaving StepGateway should be ignored: paired=%d step=%v", paired, view.Step())
	}
}

func TestModelWorkDoesNotCancelGatewayConnect(t *testing.T) {
	srv, _ := newMockGatewayServer(t, true)
	view, _, _, _, _ := newTestHarness(t, srv, false, 1160, 760)
	view.Open()

	gen := view.nextConnectGen()
	view.connecting = true
	_, _ = view.beginModelWork()
	if view.connectGen != gen || !view.connecting {
		t.Fatalf("beginModelWork must not cancel gateway connection: connectGen=%d want=%d connecting=%v", view.connectGen, gen, view.connecting)
	}
}
