package settings

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/testgateway"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// Use the real local control plane except for the individual response under test.
func settingsWindow(t *testing.T, width int, intercept func(http.ResponseWriter, *http.Request) bool) (*View, *ui.Tester, func()) {
	t.Helper()
	local, _ := startSettingsGateway(t)
	if intercept != nil {
		target, err := url.Parse(local.URL)
		if err != nil {
			t.Fatal(err)
		}
		proxy := httputil.NewSingleHostReverseProxy(target)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !intercept(w, r) {
				proxy.ServeHTTP(w, r)
			}
		}))
		t.Cleanup(server.Close)
		local = testgateway.Local{URL: server.URL, Token: local.Token}
	}
	s := store.NewAppStore(t.Context(), nil, local)
	t.Cleanup(s.Close)
	events := make(chan func(), 128)
	s.Dispatch = func(fn func()) {
		select {
		case events <- fn:
		case <-t.Context().Done():
		}
	}
	if res := <-s.ConnectLocal(); res.Err != nil {
		t.Fatal(res.Err)
	}
	v, tt := fixtureView(width, 530, false)
	v.store = s
	v.Open()
	t.Cleanup(v.Close)
	tt.Frame()
	settle := func() {
		t.Helper()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		for v.busy {
			select {
			case fn := <-events:
				fn()
			case <-timer.C:
				t.Fatal("settings request timed out")
			}
		}
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
	}
	return v, tt, settle
}

func TestSettingsWidenRestoresVisibleDetail(t *testing.T) {
	v, tt, settle := settingsWindow(t, 760, nil)
	if err := tt.Click(v.t("Models")); err != nil {
		t.Fatal(err)
	}
	settle()
	if !v.loaded || !v.detail {
		t.Fatal("model settings were not loaded")
	}
	if err := tt.Click(v.t("Back")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if v.loaded || v.detail || v.busy {
		t.Fatal("narrow menu still has an active detail")
	}
	tt.SetSize(1024, 530)
	tt.Frame()
	if !v.loaded || v.busy || !tt.HasText(v.t("EmptyModels")) {
		t.Errorf("widen did not reuse the current snapshot: %v", tt.Texts())
	}
	state := v.store.SettingsState()
	state.Epoch++
	v.Sync(state)
	if !v.busy {
		t.Fatal("visible detail ignored the settings event")
	}
	settle()
	if err := v.problem; err != "" {
		t.Fatal(err)
	}
	tt.SetSize(760, 530)
	tt.Frame()
	if v.detail {
		v.Back()
	}
	state.Epoch++
	v.Sync(state)
	if v.busy || v.loaded {
		t.Fatal("a hidden page refetched data")
	}
	tt.SetSize(1160, 530)
	tt.Frame()
	if !v.busy || v.loaded {
		t.Fatal("widen should reload invalidated data exactly once")
	}
	settle()
	if !v.loaded || v.problem != "" {
		t.Fatalf("no fresh data: %s", v.problem)
	}
}

func TestSettingsWidenAfterFailedRead(t *testing.T) {
	var failed atomic.Bool
	v, tt, settle := settingsWindow(t, 760, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/v1/skills" || failed.Swap(true) {
			return false
		}
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return true
	})
	v.show(Skills)
	settle()
	if v.problem == "" || v.loaded {
		t.Fatal("first read should fail")
	}
	if !v.Back() {
		t.Fatal("expected a narrow page")
	}
	tt.Frame()
	tt.SetSize(1100, 530)
	tt.Frame()
	settle()
	if v.problem != "" || !v.loaded {
		t.Fatalf("a recovered page still shows the old error: %q", v.problem)
	}
}

func TestAudioSnapshotIsNotRolledBackByStoreNotifications(t *testing.T) {
	v, _, settle := settingsWindow(t, 1160, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != protocol.AudioStatusRoute {
			return false
		}
		_ = json.NewEncoder(w).Encode(fixtureData().Audio)
		return true
	})
	send := func(status string) {
		model := fixtureData().Audio.AudioModel
		model.Status = status
		payload, err := json.Marshal(model)
		if err != nil {
			t.Fatal(err)
		}
		v.store.ApplyControlEvent(v.gateway.Connection.ID, protocol.ControlEvent{Kind: protocol.AudioModelEvent, Payload: payload})
		v.Sync(v.store.SettingsState())
	}
	send("downloading")
	v.show(Voice)
	settle()
	if v.data.Audio.Status != "installed" {
		t.Fatal("unexpected HTTP status")
	}
	v.Sync(v.store.SettingsState())
	if v.data.Audio.Status != "installed" {
		t.Error("an unrelated update rewound the current status")
	}
	v.show(General)
	v.Sync(v.store.SettingsState())
	v.show(Voice)
	if v.data.Audio.Status != "installed" || v.busy {
		t.Error("the previous event replaced the cached status")
	}
	v.show(General)
	send("loading")
	v.show(Voice)
	if v.data.Audio.Status != "loading" {
		t.Fatal("a new event for a hidden page was dropped")
	}
	send("loaded")
	if v.data.Audio.Status != "loaded" {
		t.Error("a new event for the visible page was dropped")
	}
}

func TestSettingsFailedRefreshOffersVisibleRetry(t *testing.T) {
	var fail atomic.Bool
	var reads atomic.Int32
	v, tt, settle := settingsWindow(t, 1160, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/v1/skills" {
			return false
		}
		reads.Add(1)
		if fail.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return true
		}
		skills := make([]client.Skill, 140)
		for i := range skills {
			name := fmt.Sprintf("skill-%03d", i)
			skills[i] = client.Skill{ID: name, Name: name, Source: "builtin", Enabled: true}
		}
		_ = json.NewEncoder(w).Encode(skills)
		return true
	})
	v.show(Skills)
	settle()
	if !v.loaded || len(v.data.Skills) != 140 {
		t.Fatal("missing initial data")
	}
	v.lists[Skills].ScrollToEnd()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	v.show(General)
	tt.Frame()
	key := pages[Skills].section
	entry := v.recent[key]
	entry.at = time.Now().Add(-2 * reuseFor)
	v.recent[key] = entry
	fail.Store(true)
	v.show(Skills)
	settle()
	if !v.loaded || !tt.HasText("skill-139") {
		t.Fatal("lost cached rows or scroll position")
	}
	retry, ok := tt.AccessByRole(ui.RoleButton, v.t("Retry"))
	if !ok || retry.Bounds.H <= 0 || retry.Bounds.Y < 0 || retry.Bounds.Y+retry.Bounds.H > 530 {
		t.Fatalf("no retry in viewport: %+v", retry.Bounds)
	}
	if !v.locked() || !tt.HasText(v.t("RefreshFailed")) {
		t.Error("failed refresh must visibly mark the current snapshot read-only")
	}
	v.patch(map[string]any{"voice": map[string]string{"provider": "local"}})
	if v.writing {
		t.Fatal("submitted an edit against a failed revision")
	}
	if _, ok := v.recent[key]; ok {
		t.Error("failed revision remained reusable")
	}
	if reads.Load() != 2 {
		t.Errorf("refresh loop: %d reads", reads.Load())
	}
	saveView(t, tt, "settings-refresh-failed")
	tt.SetSize(320, 640)
	tt.Frame()
	retry, ok = tt.AccessByRole(ui.RoleButton, v.t("Retry"))
	if !ok || retry.Bounds.W <= 0 || retry.Bounds.X+retry.Bounds.W > 320 || retry.Bounds.Y+retry.Bounds.H > 640 {
		t.Fatalf("narrow retry was clipped: %+v", retry.Bounds)
	}
	saveView(t, tt, "settings-refresh-failed-narrow")
	fail.Store(false)
	x, y := retry.Bounds.X+retry.Bounds.W/2, retry.Bounds.Y+retry.Bounds.H/2
	tt.FingerDown(x, y)
	tt.FingerUp(x, y)
	settle()
	if _, ok = tt.AccessByRole(ui.RoleButton, v.t("Retry")); ok || !v.loaded || v.locked() || reads.Load() != 3 || v.problem != "" {
		t.Fatalf("retry didn't recover: reads %d, problem %q", reads.Load(), v.problem)
	}
}

func TestSettingsForbiddenRetainsChatOnlyRestrictions(t *testing.T) {
	v, tt, settle := settingsWindow(t, 1160, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/v1/auth/me" {
			return false
		}
		fmt.Fprint(w, `{"scopes":["chat"]}`)
		return true
	})
	v.show(Voice)
	settle()
	if v.canRead || !v.loaded || !v.permissionsKnown {
		t.Fatal("chat-only voice was not initialized")
	}
	v.show(Models)
	settle()
	if !tt.HasText(v.t("Forbidden")) {
		t.Fatal("missing denial")
	}
	for page, keyword := range map[Page]string{Skills: "Import", Accounts: "Key", Models: "Temperature"} {
		v.query = v.t(keyword)
		if v.matchesPage(page) {
			t.Errorf("forbidden search matched %s", keyword)
		}
	}
	// An unrelated store notification may carry the info from before
	// the device lost access. It must not restore an old grant.
	v.Sync(v.store.SettingsState())
	v.query = ""
	v.show(Voice)
	if !v.loaded || v.busy || v.canManage || v.canRead {
		t.Fatal("valid chat-only voice projection was discarded or elevated")
	}
}

func TestVoiceEventDuringLoadWinsOverOlderResponse(t *testing.T) {
	returning := make(chan struct{})
	release := make(chan struct{})
	v, _, settle := settingsWindow(t, 1160, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != protocol.AudioStatusRoute {
			return false
		}
		old := fixtureData().Audio
		old.Status, old.Installed, old.Progress = "downloading", false, 0.4
		select {
		case <-returning:
		default:
			close(returning)
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return true
		}
		_ = json.NewEncoder(w).Encode(old)
		return true
	})
	v.show(Voice)
	select {
	case <-returning:
	case <-time.After(5 * time.Second):
		t.Fatal("audio request not started")
	}
	next := fixtureData().Audio.AudioModel
	state := v.store.SettingsState()
	state.Audio = &next
	v.Sync(state)
	close(release)
	settle()
	if !v.data.Audio.Installed || !v.recent["voice"].data.Audio.Installed {
		t.Fatal("a delayed response discarded a new audio event")
	}
}

func TestSettingsDeniedWriteAndInvalidSession(t *testing.T) {
	var unauthorized atomic.Bool
	v, _, settle := settingsWindow(t, 1160, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/v1/config" && r.Method == http.MethodPatch {
			w.WriteHeader(http.StatusForbidden)
			return true
		}
		if unauthorized.Load() && r.URL.Path == "/v1/auth/me" {
			w.WriteHeader(http.StatusUnauthorized)
			return true
		}
		return false
	})
	v.show(Models)
	settle()
	if !v.canManage {
		t.Fatal("expected an administrator")
	}
	v.patch(map[string]any{"voice": map[string]string{"provider": "local"}})
	settle()
	if !v.permissionsKnown || v.canManage || !v.canRead || v.loaded || len(v.recent) != 0 {
		t.Fatal("a forbidden write should clear privileged data, not known read access")
	}
	v.Sync(v.store.SettingsState())
	v.query = v.t("Key")
	if v.canManage || v.matchesPage(Accounts) {
		t.Fatal("unrelated store update replayed old admin access")
	}
	v.query = ""
	v.show(Accounts)
	settle()
	if !v.loaded {
		t.Fatal("fresh authenticated read was blocked")
	}
	unauthorized.Store(true)
	v.reload()
	settle()
	v.query = v.t("Key")
	if v.loaded || v.canRead || v.canManage || len(v.recent) != 0 || v.matchesPage(Accounts) {
		t.Fatal("unauthenticated session retained data or admin keywords")
	}
}

func TestSettingsRevisionMismatchExpiresRelatedPages(t *testing.T) {
	var mixed atomic.Bool
	v, tt, settle := settingsWindow(t, 1160, func(w http.ResponseWriter, r *http.Request) bool {
		if mixed.Load() && r.URL.Path == "/v1/models" {
			w.Header().Set("ETag", "changed")
			fmt.Fprint(w, "[]")
			return true
		}
		return false
	})
	v.show(Voice)
	settle()
	v.show(Accounts)
	settle()
	if len(v.recent) != 2 {
		t.Fatalf("expected two cached sections, got %d", len(v.recent))
	}
	mixed.Store(true)
	v.reload()
	settle()
	if !v.loaded || !v.locked() || len(v.recent) != 0 || !tt.HasText(v.t("RefreshFailed")) {
		t.Fatal("conflict failed to protect the stale view and invalidate other cached pages")
	}
	mixed.Store(false)
	if err := tt.Click(v.t("Retry")); err != nil {
		t.Fatal(err)
	}
	settle()
	if !v.loaded || v.locked() || len(v.recent) != 1 {
		t.Fatal("read-only retry failed to restore settings")
	}
}
