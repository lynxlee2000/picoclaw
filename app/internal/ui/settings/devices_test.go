package settings

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/landiscovery"
)

type fakeLocalHost struct {
	url   string
	token string
}

func (f fakeLocalHost) LocalAvailable() bool { return true }
func (f fakeLocalHost) ConnectLocal(_ context.Context, _ string) (*client.GatewayClient, error) {
	return client.New(f.url, f.token)
}

type fakeSecrets struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (f *fakeSecrets) Get(k string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.data[k]
	if !ok {
		return nil, store.ErrSecretNotFound
	}
	return v, nil
}
func (f *fakeSecrets) Set(k string, v []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.data == nil {
		f.data = map[string][]byte{}
	}
	f.data[k] = append([]byte(nil), v...)
	return nil
}
func (f *fakeSecrets) Delete(k string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.data, k)
	return nil
}

func TestDevicesPageDesktopListDetailAndQRPairing(t *testing.T) {
	var mu sync.Mutex
	devices := []protocol.Device{
		{
			ID:          "dev_iphone",
			Name:        "iPhone 17",
			Platform:    "ios",
			Principal:   "owner",
			Scopes:      []string{"*"},
			CreatedAt:   time.Now().Add(-24 * time.Hour),
			LastSeenAt:  time.Now().Add(-4 * time.Hour),
			Online:      false,
			ActiveRoute: protocol.RouteTailscale,
			LastIP:      "100.88.12.9",
		},
		{
			ID:          "dev_mac_peer",
			Name:        "macOS版Chrome",
			Platform:    "macos",
			Principal:   "owner",
			Scopes:      []string{"*"},
			CreatedAt:   time.Now().Add(-2 * time.Hour),
			LastSeenAt:  time.Now(),
			Online:      true,
			ActiveRoute: protocol.RouteLAN,
			LastIP:      "192.168.1.44",
		},
	}

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/info":
			_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{
				GatewayID:         "gw-desktop",
				HostName:          "Lee的MacBook Pro",
				OwnerName:         "Owner",
				Platform:          "macos",
				Version:           "1.2.3",
				CanReadSettings:   true,
				CanManageSettings: true,
				Routes: []protocol.EndpointRoute{
					{Kind: protocol.RouteLAN, URL: "http://192.168.1.10:18790"},
					{Kind: protocol.RouteTailscale, URL: "http://100.90.5.8:18790"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/auth/me":
			_ = json.NewEncoder(w).Encode(protocol.Device{
				ID: "local-pid", Name: "Lee的MacBook Pro", Platform: "macos",
				Principal: "owner", Scopes: []string{"*"}, Online: true, ActiveRoute: protocol.RouteLocal,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/auth/devices":
			_ = json.NewEncoder(w).Encode(devices)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/pairing/tickets":
			ticket := protocol.PairingTicket{
				ID:          "t_1",
				Code:        "PAIR-9988",
				ExpiresAt:   time.Now().Add(5 * time.Minute),
				Fingerprint: "gw-desktop",
				HostName:    "Lee的MacBook Pro",
				Routes: []protocol.EndpointRoute{
					{Kind: protocol.RouteLAN, URL: "http://192.168.1.10:18790"},
					{Kind: protocol.RouteTailscale, URL: "http://100.90.5.8:18790"},
				},
			}
			ticket.PairLink = protocol.EncodePairLink(ticket)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(ticket)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/auth/devices/"):
			id := strings.TrimPrefix(r.URL.Path, "/v1/auth/devices/")
			for i := range devices {
				if devices[i].ID == id {
					now := time.Now()
					devices[i].RevokedAt = &now
				}
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	reg := store.NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), &fakeSecrets{})
	appStore := store.NewAppStore(context.Background(), reg, fakeLocalHost{url: srvURL, token: "pid-tok"})
	defer appStore.Close()
	if res := <-appStore.ConnectLocal(); res.Err != nil {
		t.Fatalf("ConnectLocal: %v", res.Err)
	}

	dispatchCh := make(chan func(), 64)
	appStore.SetDispatch(func(fn func()) { dispatchCh <- fn })
	drain := func(tt *ui.Tester) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			drained := false
			for {
				select {
				case fn := <-dispatchCh:
					fn()
					drained = true
				default:
					goto done
				}
			}
		done:
			if drained {
				tt.Frame()
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
	}

	v := New(appStore, nil)
	appStore.SetNotify(func(store.Change) { v.Sync(appStore.SettingsState()) })
	v.Open()
	tt := ui.NewTester(func(c *ui.Context) {
		w, _ := c.Size()
		th, p := theme.BuildAccent(true, v.Prefs.Value.Accent)
		ui.Themed(c, th).Fill().Children(func() { v.Render(c, p, w < theme.NarrowWidth, false, func() {}) })
	}, 1160, 760)
	tt.SetLocale("zh-Hans")
	tt.SetDark(true)
	tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 66, Bottom: 26})
	v.Invalidate = func() {}
	tt.Frame()

	// Navigate to Devices page
	if err := tt.Click("设备"); err != nil {
		t.Fatalf("click 设备: %v", err)
	}
	tt.Frame()
	drain(tt)

	// Verify both sections & devices render
	for _, want := range []string{"本设备", "手机和电脑", "Lee的MacBook Pro", "iPhone 17", "macOS版Chrome", "添加设备"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in Devices page: %v", want, tt.Texts())
		}
	}

	// Open "本设备" detail and verify LAN, Tailscale, and Cloud relay placeholder
	if err := tt.Click("Lee的MacBook Pro"); err != nil {
		t.Fatalf("click 本设备: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"连接线路", "局域网", "Tailscale", "云端中继", "http://192.168.1.10:18790", "http://100.90.5.8:18790"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in self detail: %v", want, tt.Texts())
		}
	}

	// Go back to Devices list
	if err := tt.Click("设备列表"); err != nil {
		t.Fatalf("click 设备列表: %v", err)
	}
	tt.Frame()

	// Open QR pairing modal
	if err := tt.Click("添加设备"); err != nil {
		t.Fatalf("click 添加设备: %v", err)
	}
	tt.Frame()
	drain(tt)
	if !v.dev.qrOpen || v.dev.qrImage == nil {
		t.Fatalf("expected QR modal open with decoded QR image: open=%v img=%v err=%q", v.dev.qrOpen, v.dev.qrImage, v.dev.qrError)
	}
	if !tt.HasText("PAIR-9988") {
		t.Fatalf("missing pairing code in QR modal: %v", tt.Texts())
	}
	if err := tt.Click("复制配对链接"); err != nil {
		t.Fatalf("click 复制配对链接: %v", err)
	}
	tt.Frame()
	if !strings.HasPrefix(tt.Clipboard(), "picobot://pair?") {
		t.Fatalf("expected picobot://pair link in clipboard, got %q", tt.Clipboard())
	}

	// Close QR modal via Back()
	if !v.Back() || v.dev.qrOpen {
		t.Fatal("Back() should close QR modal")
	}
	tt.Frame()

	// Click into peer device and revoke it
	if err := tt.Click("iPhone 17"); err != nil {
		t.Fatalf("click iPhone 17: %v", err)
	}
	tt.Frame()
	if !tt.HasText("100.88.12.9") || !tt.HasText("移除设备") {
		t.Fatalf("peer detail missing expected fields: %v", tt.Texts())
	}
	// Scroll the detail pane so the destructive action card below the info rows is in view.
	tt.Scroll(700, 400, 0, 400)
	tt.Frame()
	if err := tt.Click("移除设备"); err != nil {
		t.Fatalf("click 移除设备: %v", err)
	}
	tt.Frame()
	if !v.ask {
		t.Fatal("expected confirmation dialog before revoking device")
	}
	// Confirm removal via callback
	v.action()
	v.ask = false
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		drain(tt)
		if !tt.HasText("iPhone 17") {
			break
		}
	}
	if tt.HasText("iPhone 17") {
		t.Fatalf("revoked device should disappear from list: %v", tt.Texts())
	}
	// Advance past the 1800ms "Device removed" toast timeout and verify the view settles.
	tt.Advance(2500 * time.Millisecond)
	tt.Frame()
	if tt.FramePending() {
		t.Fatal("idle Devices page should not keep frames pending")
	}
}

func TestDevicesPageMobileSignOutAndSwitchGateway(t *testing.T) {
	newMock := func(id, name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/info":
				_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{
					GatewayID: id, HostName: name, OwnerName: "Owner", Platform: "macos",
					CanReadSettings: true, CanManageSettings: true,
				})
			case "/v1/auth/me":
				_ = json.NewEncoder(w).Encode(protocol.Device{
					ID: "dev_me", Name: "我的 iPhone", Platform: "ios", Online: true, ActiveRoute: protocol.RouteLAN,
				})
			case "/v1/auth/devices":
				_ = json.NewEncoder(w).Encode([]protocol.Device{
					{ID: "dev_me", Name: "我的 iPhone", Platform: "ios", Online: true},
				})
			default:
				http.NotFound(w, r)
			}
		}))
	}
	srvA := newMock("gw-home", "家里的 Mac")
	defer srvA.Close()
	srvB := newMock("gw-office", "公司的 Mac")
	defer srvB.Close()

	reg := store.NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), &fakeSecrets{})
	// nil local host => mobile mode (LocalAvailable() == false)
	appStore := store.NewAppStore(context.Background(), reg, nil)
	defer appStore.Close()
	if res := <-appStore.ConnectRemote(srvA.URL, "tok-a"); res.Err != nil {
		t.Fatal(res.Err)
	}
	if res := <-appStore.ConnectRemote(srvB.URL, "tok-b"); res.Err != nil {
		t.Fatal(res.Err)
	}

	dispatchCh := make(chan func(), 64)
	appStore.SetDispatch(func(fn func()) { dispatchCh <- fn })
	drain := func(tt *ui.Tester) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			got := false
			for {
				select {
				case fn := <-dispatchCh:
					fn()
					got = true
				default:
					goto done
				}
			}
		done:
			if got {
				tt.Frame()
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
	}

	v := New(appStore, nil)
	appStore.SetNotify(func(store.Change) { v.Sync(appStore.SettingsState()) })
	v.Open()
	tt := ui.NewTester(func(c *ui.Context) {
		w, _ := c.Size()
		th, p := theme.BuildAccent(false, v.Prefs.Value.Accent)
		ui.Themed(c, th).Fill().Children(func() { v.Render(c, p, w < theme.NarrowWidth, false, func() {}) })
	}, 375, 812)
	tt.SetLocale("zh-Hans")
	v.Invalidate = func() {}
	tt.Frame()

	if err := tt.Click("设备"); err != nil {
		t.Fatalf("click 设备 on mobile: %v", err)
	}
	tt.Frame()
	drain(tt)

	for _, want := range []string{"本设备", "手机和电脑", "已保存节点", "家里的 Mac", "公司的 Mac", "切换", "退出当前 Gateway"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q on mobile Devices page: %v", want, tt.Texts())
		}
	}

	// Switch to 家里的 Mac
	if err := tt.Click("切换"); err != nil {
		t.Fatalf("click 切换: %v", err)
	}
	tt.Frame()
	if got := appStore.Snapshot().ActiveGatewayID; got != "gw-home" {
		t.Fatalf("expected active gateway gw-home after switch, got %q", got)
	}

	// Sign out of active gateway
	v.signOutGateway("gw-home")
	signOutDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(signOutDeadline) {
		drain(tt)
		if appStore.Snapshot().ActiveGatewayID == "gw-office" && !v.dev.working {
			break
		}
	}
	if got := appStore.Snapshot().ActiveGatewayID; got != "gw-office" {
		t.Fatalf("expected active gateway to fall back to gw-office after sign-out, got %q", got)
	}
}

type fakeQRScanner struct {
	closed bool
}

func (f *fakeQRScanner) Preview() ui.NativeWebView { return nil }
func (f *fakeQRScanner) Close()                    { f.closed = true }

func TestDevicesPageMobileQRScannerAndLANDiscovery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/info":
			if r.Header.Get("Authorization") == "" {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(protocol.APIErrorBody{Error: "unauthorized"})
				return
			}
			_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{
				GatewayID: "gw-scan", HostName: "Studio-Mac", OwnerName: "Owner", Platform: "macos",
				CanReadSettings: true, CanManageSettings: true,
			})
		case "/v1/pairing/exchange":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(protocol.PairingResult{
				DeviceID: "dev_phone", Token: "tok_scanned",
				GatewayInfo: protocol.GatewayInfo{GatewayID: "gw-scan", HostName: "Studio-Mac", OwnerName: "Owner", Platform: "macos"},
			})
		case "/v1/auth/me":
			_ = json.NewEncoder(w).Encode(protocol.Device{ID: "dev_phone", Name: "iPhone", Platform: "ios", Online: true})
		case "/v1/auth/devices":
			_ = json.NewEncoder(w).Encode([]protocol.Device{{ID: "dev_phone", Name: "iPhone", Platform: "ios", Online: true}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	reg := store.NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), &fakeSecrets{})
	appStore := store.NewAppStore(context.Background(), reg, nil)
	defer appStore.Close()
	appStore.DiscoverLAN = func(context.Context, time.Duration) ([]landiscovery.DiscoveredGateway, error) {
		return []landiscovery.DiscoveredGateway{{
			GatewayID: "gw-lan-1",
			HostName:  "Studio-Mac",
			Platform:  "macos",
			Port:      18790,
			Addresses: []string{"192.168.1.55"},
		}}, nil
	}

	dispatchCh := make(chan func(), 64)
	appStore.SetDispatch(func(fn func()) { dispatchCh <- fn })
	drain := func(tt *ui.Tester) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			got := false
			for {
				select {
				case fn := <-dispatchCh:
					fn()
					got = true
				default:
					goto done
				}
			}
		done:
			if got {
				tt.Frame()
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
	}

	var onQR func(string)
	scanner := &fakeQRScanner{}
	v := New(appStore, nil)
	appStore.SetNotify(func(store.Change) { v.Sync(appStore.SettingsState()) })
	v.StartQRScanner = func(cb func(string)) (QRScanner, error) {
		onQR = cb
		return scanner, nil
	}
	v.Open()
	tt := ui.NewTester(func(c *ui.Context) {
		w, _ := c.Size()
		th, p := theme.BuildAccent(false, v.Prefs.Value.Accent)
		ui.Themed(c, th).Fill().Children(func() { v.Render(c, p, w < theme.NarrowWidth, false, func() {}) })
	}, 375, 812)
	tt.SetLocale("zh-Hans")
	v.Invalidate = func() {}
	tt.Frame()

	if err := tt.Click("设备"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("连接设备"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// Switch to Manual tab and test mDNS LAN discovery
	if err := tt.Click("手动输入"); err != nil {
		t.Fatalf("click 手动输入: %v", err)
	}
	tt.Frame()
	if err := tt.Click("扫描局域网设备"); err != nil {
		t.Fatalf("click 扫描局域网设备: %v", err)
	}
	tt.Frame()
	drain(tt)
	if !tt.HasText("Studio-Mac") || !tt.HasText("192.168.1.55:18790") {
		t.Fatalf("expected discovered LAN gateway in modal: %v", tt.Texts())
	}
	if err := tt.Click("Studio-Mac"); err != nil {
		t.Fatalf("click discovered LAN gateway: %v", err)
	}
	tt.Frame()
	if v.dev.pairAddress != "http://192.168.1.55:18790" {
		t.Fatalf("pairAddress = %q, want http://192.168.1.55:18790", v.dev.pairAddress)
	}

	// Switch back to QR tab and simulate native camera scanning a multi-route pair link
	if err := tt.Click("扫码 / 链接"); err != nil {
		t.Fatalf("click 扫码 / 链接: %v", err)
	}
	tt.Frame()
	if err := tt.Click("扫描二维码"); err != nil {
		t.Fatalf("click 扫描二维码: %v", err)
	}
	tt.Frame()
	if onQR == nil {
		t.Fatal("expected StartQRScanner callback to be registered")
	}
	link := protocol.EncodePairLink(protocol.PairingTicket{
		Code:        "QR-CODE",
		Fingerprint: "gw-scan",
		HostName:    "Studio-Mac",
		Routes:      []protocol.EndpointRoute{{Kind: protocol.RouteLAN, URL: srv.URL}},
	})
	onQR(link)
	pairDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(pairDeadline) {
		drain(tt)
		if appStore.Snapshot().ActiveGatewayID == "gw-scan" && !v.dev.pairOpen {
			break
		}
	}
	if !scanner.closed || appStore.Snapshot().ActiveGatewayID != "gw-scan" || v.dev.pairOpen {
		t.Fatalf("QR scan pairing failed: closed=%v active=%q open=%v err=%q", scanner.closed, appStore.Snapshot().ActiveGatewayID, v.dev.pairOpen, v.dev.pairError)
	}
	// Verify post-pair completion ran even with production Notify -> Sync wired.
	if !v.dev.loaded && !v.dev.loading {
		t.Fatalf("expected post-pair loadDevices to run on gw-scan")
	}
}

func TestDevicesRouteSwitchKeepsDrillDownAndCompletesWithNotifySync(t *testing.T) {
	var routeBURL string
	newRouteServer := func() *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/info":
				routes := []protocol.EndpointRoute{{Kind: protocol.RouteLAN, URL: routeBURL}}
				_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{
					GatewayID: "gw-route", HostName: "Home-Mac", OwnerName: "Owner", Platform: "macos",
					CanReadSettings: true, CanManageSettings: true, Routes: routes,
				})
			case "/v1/auth/me":
				_ = json.NewEncoder(w).Encode(protocol.Device{ID: "dev_phone", Name: "Phone", Platform: "ios", Online: true})
			case "/v1/auth/devices":
				_ = json.NewEncoder(w).Encode([]protocol.Device{{ID: "dev_phone", Name: "Phone", Platform: "ios", Online: true}})
			default:
				http.NotFound(w, r)
			}
		}))
	}
	srvA := newRouteServer()
	defer srvA.Close()
	srvB := newRouteServer()
	defer srvB.Close()
	routeBURL = srvB.URL

	reg := store.NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), &fakeSecrets{})
	appStore := store.NewAppStore(context.Background(), reg, nil)
	defer appStore.Close()
	if res := <-appStore.ConnectRemote(srvA.URL, "tok-r"); res.Err != nil {
		t.Fatal(res.Err)
	}

	dispatchCh := make(chan func(), 128)
	appStore.SetDispatch(func(fn func()) { dispatchCh <- fn })
	v := New(appStore, nil)
	appStore.SetNotify(func(store.Change) { v.Sync(appStore.SettingsState()) })
	v.Open()
	defer v.Close()
	tt := ui.NewTester(func(c *ui.Context) {
		w, _ := c.Size()
		th, p := theme.BuildAccent(false, v.Prefs.Value.Accent)
		ui.Themed(c, th).Fill().Children(func() { v.Render(c, p, w < theme.NarrowWidth, false, func() {}) })
	}, 1160, 760)
	tt.SetLocale("zh-Hans")
	v.Invalidate = func() {}

	drainUntil := func(cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			for {
				select {
				case fn := <-dispatchCh:
					fn()
				default:
					goto next
				}
			}
		next:
			tt.Frame()
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for condition: selectedKind=%q working=%v probing=%v probes=%d", v.dev.selectedKind, v.dev.working, v.dev.probing, len(v.dev.probes))
	}

	v.show(Devices)
	drainUntil(func() bool { return v.dev.loaded && !v.dev.loading })
	v.dev.selectedKind = "host"
	v.dev.selectedID = "gw-route"
	tt.Frame()

	sawSwitchedToast := false
	v.selectRoute("gw-route", srvB.URL)
	drainUntil(func() bool {
		if v.notice == v.t("RouteSwitched") || tt.HasText(v.t("RouteSwitched")) {
			sawSwitchedToast = true
		}
		return !v.dev.working && !v.dev.probing && len(v.dev.probes) > 0 && appStore.GatewaysSummary()[0].Endpoint == srvB.URL
	})
	if v.dev.selectedKind != "host" || v.dev.selectedID != "gw-route" {
		t.Fatalf("same-gateway route switch wiped drill-down state: kind=%q id=%q", v.dev.selectedKind, v.dev.selectedID)
	}
	if !sawSwitchedToast {
		t.Fatal("same-gateway route switch toast was swallowed by Sync")
	}
}

func TestDevicesSwitchGatewayOnlyQueriesTargetConnection(t *testing.T) {
	var mu sync.Mutex
	var hitsA, hitsB int
	newMock := func(id, name string, counter *int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/auth/devices" {
				mu.Lock()
				*counter++
				mu.Unlock()
			}
			switch r.URL.Path {
			case "/v1/info":
				_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{
					GatewayID: id, HostName: name, OwnerName: "Owner", Platform: "macos",
					CanReadSettings: true, CanManageSettings: true,
				})
			case "/v1/auth/me":
				_ = json.NewEncoder(w).Encode(protocol.Device{ID: "dev_me", Name: "Phone", Platform: "ios", Online: true})
			case "/v1/auth/devices":
				_ = json.NewEncoder(w).Encode([]protocol.Device{{ID: "dev_me", Name: "Phone", Platform: "ios", Online: true}})
			default:
				http.NotFound(w, r)
			}
		}))
	}
	srvA := newMock("gw-a", "Mac-A", &hitsA)
	defer srvA.Close()
	srvB := newMock("gw-b", "Mac-B", &hitsB)
	defer srvB.Close()

	reg := store.NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), &fakeSecrets{})
	appStore := store.NewAppStore(context.Background(), reg, nil)
	defer appStore.Close()
	if res := <-appStore.ConnectRemote(srvA.URL, "tok-a"); res.Err != nil {
		t.Fatal(res.Err)
	}
	if res := <-appStore.ConnectRemote(srvB.URL, "tok-b"); res.Err != nil {
		t.Fatal(res.Err)
	}

	dispatchCh := make(chan func(), 128)
	appStore.SetDispatch(func(fn func()) { dispatchCh <- fn })
	v := New(appStore, nil)
	appStore.SetNotify(func(store.Change) { v.Sync(appStore.SettingsState()) })
	v.Open()
	defer v.Close()
	v.show(Devices)

	drainUntil := func(cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			for {
				select {
				case fn := <-dispatchCh:
					fn()
				default:
					goto next
				}
			}
		next:
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatal("timed out draining gateway switch")
	}

	drainUntil(func() bool { return v.dev.loaded && !v.dev.loading })
	mu.Lock()
	hitsA, hitsB = 0, 0
	mu.Unlock()

	v.switchGateway("gw-a")
	drainUntil(func() bool { return v.gateway.Connection.ID == "gw-a" && v.dev.loaded && !v.dev.loading })

	mu.Lock()
	gotA, gotB := hitsA, hitsB
	mu.Unlock()
	if gotB != 0 {
		t.Fatalf("switchGateway sent %d device requests to old gateway gw-b", gotB)
	}
	if gotA == 0 {
		t.Fatal("switchGateway did not load devices from target gateway gw-a")
	}
}

func TestOpenPairQRBeforeInitialLoadDoesNotFalseClose(t *testing.T) {
	var mu sync.Mutex
	devices := []protocol.Device{{ID: "dev_existing", Name: "Existing iPhone", Platform: "ios", Online: true}}
	releaseFirstLoad := make(chan struct{})
	firstLoadStarted := make(chan struct{})
	var firstOnce sync.Once

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/info":
			_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{
				GatewayID: "gw-qr", HostName: "Desk-Mac", OwnerName: "Owner", Platform: "macos",
				CanReadSettings: true, CanManageSettings: true,
			})
		case "/v1/auth/me":
			_ = json.NewEncoder(w).Encode(protocol.Device{ID: "local-pid", Name: "Desk-Mac", Platform: "macos", Online: true})
		case "/v1/auth/devices":
			firstOnce.Do(func() {
				close(firstLoadStarted)
				<-releaseFirstLoad
			})
			mu.Lock()
			list := append([]protocol.Device(nil), devices...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(list)
		case "/v1/pairing/tickets":
			ticket := protocol.PairingTicket{
				ID: "t_qr", Code: "PAIR-1122", ExpiresAt: time.Now().Add(5 * time.Minute),
				Fingerprint: "gw-qr", HostName: "Desk-Mac",
				Routes: []protocol.EndpointRoute{{Kind: protocol.RouteLAN, URL: "http://192.168.1.10:18790"}},
			}
			ticket.PairLink = protocol.EncodePairLink(ticket)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(ticket)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	reg := store.NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), &fakeSecrets{})
	appStore := store.NewAppStore(context.Background(), reg, fakeLocalHost{url: srv.URL, token: "pid-tok"})
	defer appStore.Close()
	if res := <-appStore.ConnectLocal(); res.Err != nil {
		t.Fatal(res.Err)
	}
	dispatchCh := make(chan func(), 128)
	appStore.SetDispatch(func(fn func()) { dispatchCh <- fn })
	v := New(appStore, nil)
	appStore.SetNotify(func(store.Change) { v.Sync(appStore.SettingsState()) })
	v.Open()
	defer v.Close()

	// Open Devices + QR modal BEFORE initial loadDevices finishes (like openQuickAddDevice).
	v.openQuickAddDevice()
	<-firstLoadStarted
	if !v.dev.qrOpen || v.dev.qrKnownIDs != nil {
		t.Fatalf("expected qrOpen=true and qrKnownIDs=nil while unloaded, got open=%v known=%v", v.dev.qrOpen, v.dev.qrKnownIDs)
	}

	close(releaseFirstLoad)
	drainUntil := func(cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			for {
				select {
				case fn := <-dispatchCh:
					fn()
				default:
					goto next
				}
			}
		next:
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting: qrOpen=%v loaded=%v qrLoading=%v known=%v", v.dev.qrOpen, v.dev.loaded, v.dev.qrLoading, v.dev.qrKnownIDs)
	}
	drainUntil(func() bool { return v.dev.loaded && !v.dev.loading && !v.dev.qrLoading })

	if !v.dev.qrOpen || v.notice != "" {
		t.Fatalf("existing device falsely closed QR modal: open=%v notice=%q", v.dev.qrOpen, v.notice)
	}
	if !v.dev.qrKnownIDs["dev_existing"] {
		t.Fatalf("baseline did not record existing device: %v", v.dev.qrKnownIDs)
	}

	// Now a genuinely new device pairs -> subsequent loadDevices must auto-close QR modal.
	mu.Lock()
	devices = append(devices, protocol.Device{ID: "dev_new_ipad", Name: "New iPad", Platform: "ios", Online: true})
	mu.Unlock()
	v.loadDevices(false)
	drainUntil(func() bool { return !v.dev.loading && !v.dev.qrOpen })
	if v.notice != v.t("DevicePaired") {
		t.Fatalf("expected DevicePaired toast after new device paired, got %q", v.notice)
	}
}

func TestDevicesModalsKeyboardSafeAreaBusyProtectionAndLeaveCancel(t *testing.T) {
	// 1. Mobile Pair Remote modal stays above the software keyboard and blocks Escape while busy.
	v, tt := fixtureView(375, 812, false)
	v.page, v.detail = Devices, true
	tt.SetInsets(44, 0, 34, 0)
	v.openPairRemoteModal()
	v.dev.pairTab = 1
	tt.Frame()
	tt.Advance(200 * time.Millisecond)

	addr, ok := tt.AccessByRole(ui.RoleTextField, v.t("PairAddress"))
	if !ok {
		t.Fatalf("missing pair address input: %v", tt.Texts())
	}
	tt.ClickAt(addr.Bounds.X+10, addr.Bounds.Y+addr.Bounds.H/2)
	tt.Frame()
	tt.SetInsets(44, 0, 306, 0)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if btn, ok := tt.AccessByRole(ui.RoleButton, v.t("ConnectNow")); !ok || btn.Bounds.Y+btn.Bounds.H > 812-306 {
		t.Fatalf("Connect button hidden under keyboard: %+v", btn.Bounds)
	}

	// While pairBusy is true, Escape and Back must NOT close the modal.
	v.dev.pairBusy = true
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !v.dev.pairOpen || !v.Back() || !v.dev.pairOpen {
		t.Fatal("busy pair modal dismissed on Escape/Back")
	}
	v.dev.pairBusy = false

	// 2. Desktop minimum 760x530 QR modal fits within viewport without clipping footer buttons.
	dv, dtt := fixtureView(760, 530, false)
	dv.page, dv.detail = Devices, true
	dv.dev.qrOpen = true
	dv.dev.qrTicket = protocol.PairingTicket{
		Code:      "PAIR-530",
		PairLink:  "picobot://pair?code=PAIR-530",
		ExpiresAt: time.Now().Add(3 * time.Minute),
		Routes:    []protocol.EndpointRoute{{Kind: protocol.RouteLAN, URL: "http://192.168.1.10:18790"}},
	}
	dtt.Frame()
	dtt.Advance(200 * time.Millisecond)
	if refreshBtn, ok := dtt.AccessByRole(ui.RoleButton, dv.t("RefreshQR")); !ok || refreshBtn.Bounds.Y+refreshBtn.Bounds.H > 530 {
		t.Fatalf("QR modal footer clipped at 760x530: %+v", refreshBtn.Bounds)
	}

	// While qrLoading is true, Escape must NOT dismiss the QR modal.
	dv.dev.qrLoading = true
	dtt.Frame()
	dtt.Key(0, ui.KeyEscape)
	dtt.Frame()
	if !dv.dev.qrOpen {
		t.Fatal("loading QR modal dismissed on Escape")
	}

	// 3. Leaving Devices page cancels in-flight device work.
	dv.dev.loading = true
	dv.dev.probing = true
	dv.dev.scanningLAN = true
	ctx, gen := dv.devContext()
	dv.show(General)
	if ctx.Err() == nil || dv.dev.gen == gen || dv.dev.loading || dv.dev.probing || dv.dev.scanningLAN || dv.dev.qrOpen {
		t.Fatalf("leaving Devices did not cancel in-flight device work: err=%v gen=%d/%d loading=%v qrOpen=%v", ctx.Err(), gen, dv.dev.gen, dv.dev.loading, dv.dev.qrOpen)
	}

	// 4. Device error text maps non-API errors to localized text instead of raw English err.Error().
	raw := dv.deviceErrorText(context.DeadlineExceeded)
	if strings.Contains(strings.ToLower(raw), "deadline") {
		t.Fatalf("deviceErrorText leaked raw Go error string: %q", raw)
	}
}
