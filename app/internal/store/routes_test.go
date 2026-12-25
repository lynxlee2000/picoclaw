package store

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/app/internal/teststream"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/landiscovery"
)

type memorySecrets struct {
	mu     sync.Mutex
	values map[string][]byte
	gets   atomic.Int32
	sets   atomic.Int32
	dels   atomic.Int32
}

func (m *memorySecrets) Get(key string) ([]byte, error) {
	m.gets.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, ok := m.values[key]; ok {
		return append([]byte(nil), v...), nil
	}
	return nil, ErrSecretNotFound
}

func (m *memorySecrets) Set(key string, value []byte) error {
	m.sets.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.values == nil {
		m.values = make(map[string][]byte)
	}
	m.values[key] = append([]byte(nil), value...)
	return nil
}

func (m *memorySecrets) Delete(key string) error {
	m.dels.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.values, key)
	return nil
}

func mockRemoteGatewayServer(t *testing.T, id, name string, advertised []protocol.EndpointRoute) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/info":
			if r.Header.Get("Authorization") == "" {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(protocol.APIErrorBody{Error: "unauthorized"})
				return
			}
			_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{
				GatewayID: id,
				HostName:  name,
				OwnerName: "Owner",
				Platform:  "macos",
				Routes:    advertised,
			})
		case "/v1/pairing/exchange":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(protocol.PairingResult{
				DeviceID: "dev_" + id,
				Token:    "tok_" + id,
				GatewayInfo: protocol.GatewayInfo{
					GatewayID: id,
					HostName:  name,
					OwnerName: "Owner",
					Platform:  "macos",
					Routes:    advertised,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestPairWithLinkPersistsAllRoutesAndRestoreFailsOver(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()

	live := mockRemoteGatewayServer(t, "gw-mac", "Lee-MacBook-Pro", []protocol.EndpointRoute{
		{Kind: protocol.RouteLAN, URL: deadURL},
	})
	defer live.Close()

	link := protocol.EncodePairLink(protocol.PairingTicket{
		Code:        "CODE1234",
		ExpiresAt:   time.Now().Add(5 * time.Minute),
		Fingerprint: "gw-mac",
		HostName:    "Lee-MacBook-Pro",
		Routes: []protocol.EndpointRoute{
			{Kind: protocol.RouteLAN, URL: deadURL},
			{Kind: protocol.RouteTailscale, URL: live.URL},
		},
	})

	regPath := filepath.Join(t.TempDir(), "gateways.json")
	secrets := &memorySecrets{}
	reg := NewRegistry(regPath, secrets)
	app := NewAppStore(context.Background(), reg, nil)
	defer app.Close()

	res := <-app.PairWithLink(link, "iPhone 17", "ios")
	if res.Err != nil {
		t.Fatalf("PairWithLink: %v", res.Err)
	}
	if res.Value.ID != "gw-mac" || res.Value.Name != "Lee-MacBook-Pro" || res.Value.Endpoint != live.URL {
		t.Fatalf("unexpected paired gateway: %+v", res.Value)
	}
	if len(res.Value.Routes) < 2 {
		t.Fatalf("expected all candidate routes saved, got %+v", res.Value.Routes)
	}

	// Simulate app restart when the previously preferred endpoint is dead:
	// force saved.Endpoint to deadURL while live.URL stays in Routes.
	stale := res.Value
	stale.Endpoint = deadURL
	if err := reg.Save(stale, "tok_gw-mac"); err != nil {
		t.Fatal(err)
	}
	app2 := NewAppStore(context.Background(), reg, nil)
	defer app2.Close()
	if r := <-app2.Restore(); r.Err != nil {
		t.Fatalf("Restore: %v", r.Err)
	}
	snap := app2.Snapshot()
	if len(snap.Gateways) != 1 || snap.Gateways[0].Endpoint != live.URL {
		t.Fatalf("expected Restore to fail over to %s, got %+v", live.URL, snap.Gateways)
	}
}

func TestMobileSwitchAndSignOutGateway(t *testing.T) {
	srvA := mockRemoteGatewayServer(t, "gw-a", "Mac-Home", nil)
	defer srvA.Close()
	srvB := mockRemoteGatewayServer(t, "gw-b", "Mac-Office", nil)
	defer srvB.Close()

	reg := NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), &memorySecrets{})
	app := NewAppStore(context.Background(), reg, nil)
	defer app.Close()

	if r := <-app.ConnectRemote(srvA.URL, "tok_a"); r.Err != nil {
		t.Fatalf("ConnectRemote A: %v", r.Err)
	}
	if r := <-app.ConnectRemote(srvB.URL, "tok_b"); r.Err != nil {
		t.Fatalf("ConnectRemote B: %v", r.Err)
	}
	if got := app.Snapshot().ActiveGatewayID; got != "gw-b" {
		t.Fatalf("active gateway = %q, want gw-b", got)
	}

	// Switch back to A
	_ = app.SwitchGateway("gw-a")
	if got := app.Snapshot().ActiveGatewayID; got != "gw-a" {
		t.Fatalf("after SwitchGateway: active = %q, want gw-a", got)
	}

	// Sign out of A -> falls back to B
	if r := <-app.DisconnectGateway("gw-a"); r.Err != nil {
		t.Fatalf("DisconnectGateway A: %v", r.Err)
	}
	snap := app.Snapshot()
	if snap.ActiveGatewayID != "gw-b" || len(snap.Gateways) != 1 {
		t.Fatalf("after signing out A: active=%q count=%d", snap.ActiveGatewayID, len(snap.Gateways))
	}

	// Sign out of B -> no active gateway left
	if r := <-app.DisconnectGateway("gw-b"); r.Err != nil {
		t.Fatalf("DisconnectGateway B: %v", r.Err)
	}
	snap = app.Snapshot()
	if snap.ActiveGatewayID != "" || len(snap.Gateways) != 0 {
		t.Fatalf("after signing out B: active=%q count=%d", snap.ActiveGatewayID, len(snap.Gateways))
	}
}

func hostAndPort(t *testing.T, rawURL string) (string, int) {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	host, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	return host, port
}

func TestReconcileRoutesRecoversDHCPViaMDNS(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()

	newLAN := mockRemoteGatewayServer(t, "gw-dhcp", "Studio-Mac", nil)
	defer newLAN.Close()
	host, port := hostAndPort(t, newLAN.URL)

	reg := NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), &memorySecrets{})
	if err := reg.Save(SavedGateway{
		ID:       "gw-dhcp",
		Name:     "Studio-Mac",
		Endpoint: deadURL,
		Routes:   []protocol.EndpointRoute{{Kind: protocol.RouteLAN, URL: deadURL}},
	}, "tok_dhcp"); err != nil {
		t.Fatal(err)
	}

	app := NewAppStore(context.Background(), reg, nil)
	defer app.Close()
	app.DiscoverLAN = func(context.Context, time.Duration) ([]landiscovery.DiscoveredGateway, error) {
		return []landiscovery.DiscoveredGateway{{
			GatewayID: "gw-dhcp",
			HostName:  "Studio-Mac",
			Platform:  "macos",
			Port:      port,
			Addresses: []string{host},
		}}, nil
	}

	// Restore recovers from dead DHCP IP immediately using mDNS discovery.
	if r := <-app.Restore(); r.Err != nil {
		t.Fatalf("Restore: %v", r.Err)
	}
	snap := app.Snapshot()
	if len(snap.Gateways) != 1 || snap.Gateways[0].Endpoint != newLAN.URL {
		t.Fatalf("expected DHCP recovery to %s, got %+v", newLAN.URL, snap.Gateways)
	}
}

func TestReconcileRoutesAutoUpgradesTailscaleToLAN(t *testing.T) {
	tailscaleSrv := mockRemoteGatewayServer(t, "gw-upgrade", "Home-Mac", nil)
	defer tailscaleSrv.Close()
	lanSrv := mockRemoteGatewayServer(t, "gw-upgrade", "Home-Mac", nil)
	defer lanSrv.Close()
	lanHost, lanPort := hostAndPort(t, lanSrv.URL)

	reg := NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), &memorySecrets{})
	app := NewAppStore(context.Background(), reg, nil)
	defer app.Close()
	app.DiscoverLAN = func(context.Context, time.Duration) ([]landiscovery.DiscoveredGateway, error) {
		return []landiscovery.DiscoveredGateway{{
			GatewayID: "gw-upgrade",
			HostName:  "Home-Mac",
			Platform:  "macos",
			Port:      lanPort,
			Addresses: []string{lanHost},
		}}, nil
	}

	if r := <-app.ConnectRemote(tailscaleSrv.URL, "tok_up"); r.Err != nil {
		t.Fatalf("ConnectRemote: %v", r.Err)
	}
	// Mark the current route as Tailscale and connected, simulating returning home on Tailscale.
	app.mu.Lock()
	node := app.nodeLocked("gw-upgrade")
	node.Connected = true
	node.SavedGateway.Routes = []protocol.EndpointRoute{
		{Kind: protocol.RouteTailscale, URL: tailscaleSrv.URL, Priority: protocol.RoutePriority(protocol.RouteTailscale)},
	}
	app.mu.Unlock()

	res := <-app.ReconcileRoutes(true)
	if res.Err != nil {
		t.Fatalf("ReconcileRoutes: %v", res.Err)
	}
	if res.Value != 1 {
		t.Fatalf("expected 1 upgraded gateway, got %d", res.Value)
	}
	snap := app.Snapshot()
	if len(snap.Gateways) != 1 || snap.Gateways[0].Endpoint != lanSrv.URL {
		t.Fatalf("expected automatic upgrade to LAN %s, got %+v", lanSrv.URL, snap.Gateways)
	}
}

func TestRegistrySaveMetadataDoesNotTouchSecretsAndRecoversCorruptJSON(t *testing.T) {
	regPath := filepath.Join(t.TempDir(), "gateways.json")
	secrets := &memorySecrets{}
	reg := NewRegistry(regPath, secrets)

	if err := reg.Save(SavedGateway{ID: "gw-1", Name: "Mac", Endpoint: "http://10.0.0.1:18790"}, "keep-this-token"); err != nil {
		t.Fatal(err)
	}
	getsBefore, setsBefore, delsBefore := secrets.gets.Load(), secrets.sets.Load(), secrets.dels.Load()

	if err := reg.SaveMetadata(SavedGateway{
		ID:       "gw-1",
		Name:     "Mac",
		Endpoint: "http://192.168.1.9:18790",
		Routes:   []protocol.EndpointRoute{{Kind: protocol.RouteLAN, URL: "http://192.168.1.9:18790"}},
	}); err != nil {
		t.Fatal(err)
	}
	if secrets.gets.Load() != getsBefore || secrets.sets.Load() != setsBefore || secrets.dels.Load() != delsBefore {
		t.Fatalf("SaveMetadata touched SecretStore: gets=%d->%d sets=%d->%d dels=%d->%d",
			getsBefore, secrets.gets.Load(), setsBefore, secrets.sets.Load(), delsBefore, secrets.dels.Load())
	}
	if tok, err := reg.Token("gw-1"); err != nil || tok != "keep-this-token" {
		t.Fatalf("token altered: %q %v", tok, err)
	}
	items, err := reg.List()
	if err != nil || len(items) != 1 || items[0].Endpoint != "http://192.168.1.9:18790" {
		t.Fatalf("unexpected items after SaveMetadata: %+v %v", items, err)
	}

	// Corrupt gateways.json -> backs up to .corrupt and restores writability.
	if err := os.WriteFile(regPath, []byte("{corrupt-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	items, err = reg.List()
	if err != nil || len(items) != 0 {
		t.Fatalf("expected empty list on corrupt file recovery, got %+v err=%v", items, err)
	}
	if data, err := os.ReadFile(regPath + ".corrupt"); err != nil || string(data) != "{corrupt-json" {
		t.Fatalf("expected .corrupt backup, got %q err=%v", string(data), err)
	}
	if err := reg.Save(SavedGateway{ID: "gw-2", Name: "Recovered", Endpoint: "http://192.168.1.10:18790"}, "tok2"); err != nil {
		t.Fatalf("registry should be writable after corrupt recovery: %v", err)
	}
}

func TestAddAndRemoveGatewayRouteRollBackOnPersistFailure(t *testing.T) {
	srv := mockRemoteGatewayServer(t, "gw-rb", "Mac", nil)
	defer srv.Close()

	regPath := filepath.Join(t.TempDir(), "gateways.json")
	reg := NewRegistry(regPath, &memorySecrets{})
	app := NewAppStore(t.Context(), reg, nil)
	defer app.Close()

	if r := <-app.ConnectRemote(srv.URL, "tok"); r.Err != nil {
		t.Fatal(r.Err)
	}
	manualURL := "https://mac.tail1234.ts.net"
	if r := <-app.AddGatewayRoute("gw-rb", protocol.EndpointRoute{URL: manualURL}); r.Err != nil {
		t.Fatal(r.Err)
	}

	// Make gateways.json unwritable by replacing it with a directory.
	if err := os.Remove(regPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(regPath, 0o700); err != nil {
		t.Fatal(err)
	}

	if r := <-app.AddGatewayRoute("gw-rb", protocol.EndpointRoute{URL: "https://other.example.com"}); r.Err == nil {
		t.Fatal("expected AddGatewayRoute to fail when persistence fails")
	}
	for _, r := range app.GatewaysSummary()[0].Routes {
		if r.URL == "https://other.example.com" {
			t.Fatal("failed AddGatewayRoute leaked route into memory")
		}
	}

	if r := <-app.RemoveGatewayRoute("gw-rb", manualURL); r.Err == nil {
		t.Fatal("expected RemoveGatewayRoute to fail when persistence fails")
	}
	found := false
	for _, r := range app.GatewaysSummary()[0].Routes {
		if r.URL == manualURL {
			found = true
		}
	}
	if !found {
		t.Fatal("failed RemoveGatewayRoute did not roll back route in memory")
	}
}

func TestReconcileRoutesSkipsMDNSWhenOnlineOnLAN(t *testing.T) {
	lanSrv := mockRemoteGatewayServer(t, "gw-lan", "Mac", nil)
	defer lanSrv.Close()

	app := NewAppStore(t.Context(), NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), &memorySecrets{}), nil)
	defer app.Close()

	var mdnsCalls atomic.Int32
	app.DiscoverLAN = func(context.Context, time.Duration) ([]landiscovery.DiscoveredGateway, error) {
		mdnsCalls.Add(1)
		return nil, nil
	}

	if r := <-app.ConnectRemote(lanSrv.URL, "tok"); r.Err != nil {
		t.Fatal(r.Err)
	}
	app.mu.Lock()
	node := app.nodeLocked("gw-lan")
	node.Connected = true
	node.SavedGateway.Routes = []protocol.EndpointRoute{{Kind: protocol.RouteLAN, URL: lanSrv.URL}}
	app.mu.Unlock()

	if r := <-app.ReconcileRoutes(false); r.Err != nil || r.Value != 0 {
		t.Fatalf("ReconcileRoutes(false): %+v", r)
	}
	if mdnsCalls.Load() != 0 {
		t.Fatalf("expected mDNS to be skipped when online on LAN and !force, got %d calls", mdnsCalls.Load())
	}
	if r := <-app.ReconcileRoutes(true); r.Err != nil {
		t.Fatalf("ReconcileRoutes(true): %+v", r)
	}
	if mdnsCalls.Load() != 1 {
		t.Fatalf("expected explicit force reconcile to run mDNS once, got %d calls", mdnsCalls.Load())
	}
}

func TestSwitchRemoteRouteGuardsGenerationAndActiveTurn(t *testing.T) {
	tailscaleSrv := mockRemoteGatewayServer(t, "gw-guard", "Mac", nil)
	defer tailscaleSrv.Close()
	lanSrv := mockRemoteGatewayServer(t, "gw-guard", "Mac", nil)
	defer lanSrv.Close()

	reg := NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), &memorySecrets{})
	app := NewAppStore(t.Context(), reg, nil)
	defer app.Close()

	if r := <-app.ConnectRemote(tailscaleSrv.URL, "tok"); r.Err != nil {
		t.Fatal(r.Err)
	}
	origRef := app.GatewaysSummary()[0].Connection

	// Active streaming turn blocks requireIdle switch.
	if err := app.NewChat("gw-guard"); err != nil {
		t.Fatal(err)
	}
	teststream.Apply(app, teststream.RunStarted("turn-1", time.Time{}))
	if _, err := app.switchRemoteRoute("gw-guard", lanSrv.URL, "tok", protocol.GatewayInfo{}, nil, routeSwitchOptions{
		expectedRef: origRef,
		requireIdle: true,
	}); !errors.Is(err, errStaleRouteSwitch) {
		t.Fatalf("expected errStaleRouteSwitch during active turn, got %v", err)
	}

	// Connected gateway blocks requireDisconnected switch.
	app.mu.Lock()
	app.nodeLocked("gw-guard").Connected = true
	app.mu.Unlock()
	if _, err := app.switchRemoteRoute("gw-guard", lanSrv.URL, "tok", protocol.GatewayInfo{}, nil, routeSwitchOptions{
		expectedRef:         origRef,
		requireDisconnected: true,
	}); !errors.Is(err, errStaleRouteSwitch) {
		t.Fatalf("expected errStaleRouteSwitch for connected gateway, got %v", err)
	}

	// Stale expectedRef after a newer connection does not overwrite it.
	if r := <-app.SelectGatewayRoute("gw-guard", lanSrv.URL); r.Err != nil {
		t.Fatalf("SelectGatewayRoute: %v", r.Err)
	}
	if _, err := app.switchRemoteRoute("gw-guard", tailscaleSrv.URL, "tok", protocol.GatewayInfo{}, nil, routeSwitchOptions{
		expectedRef: origRef,
	}); !errors.Is(err, errStaleRouteSwitch) {
		t.Fatalf("expected errStaleRouteSwitch for stale expectedRef, got %v", err)
	}
	if got := app.GatewaysSummary()[0].Endpoint; got != lanSrv.URL {
		t.Fatalf("stale switch overwrote endpoint: %s", got)
	}
}

func TestRestoreSharesSingleMDNSAndPersistsMetadata(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()

	lan1 := mockRemoteGatewayServer(t, "gw-r1", "Mac-1", nil)
	defer lan1.Close()
	lan2 := mockRemoteGatewayServer(t, "gw-r2", "Mac-2", nil)
	defer lan2.Close()
	h1, p1 := hostAndPort(t, lan1.URL)
	h2, p2 := hostAndPort(t, lan2.URL)

	secrets := &memorySecrets{}
	reg := NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), secrets)
	if err := reg.Save(SavedGateway{ID: "gw-r1", Name: "Mac-1", Endpoint: deadURL}, "tok1"); err != nil {
		t.Fatal(err)
	}
	if err := reg.Save(SavedGateway{ID: "gw-r2", Name: "Mac-2", Endpoint: deadURL}, "tok2"); err != nil {
		t.Fatal(err)
	}
	setsBefore := secrets.sets.Load()

	app := NewAppStore(t.Context(), reg, nil)
	defer app.Close()
	var mdnsCalls atomic.Int32
	app.DiscoverLAN = func(context.Context, time.Duration) ([]landiscovery.DiscoveredGateway, error) {
		mdnsCalls.Add(1)
		return []landiscovery.DiscoveredGateway{
			{GatewayID: "gw-r1", HostName: "Mac-1", Platform: "macos", Port: p1, Addresses: []string{h1}},
			{GatewayID: "gw-r2", HostName: "Mac-2", Platform: "macos", Port: p2, Addresses: []string{h2}},
		}, nil
	}

	if r := <-app.Restore(); r.Err != nil {
		t.Fatalf("Restore: %v", r.Err)
	}
	if mdnsCalls.Load() != 1 {
		t.Fatalf("expected 1 shared mDNS browse for 2 remote gateways, got %d", mdnsCalls.Load())
	}
	if secrets.sets.Load() != setsBefore {
		t.Fatalf("Restore metadata persistence should not rewrite secrets")
	}
	// Verify recovered endpoints were persisted to gateways.json.
	persisted, err := reg.List()
	if err != nil || len(persisted) != 2 {
		t.Fatalf("persisted list: %+v %v", persisted, err)
	}
	if persisted[0].Endpoint != lan1.URL || persisted[1].Endpoint != lan2.URL {
		t.Fatalf("recovered endpoints were not persisted: %+v", persisted)
	}

	// Verify GatewaysSummary lightweight projection.
	summaries := app.GatewaysSummary()
	if len(summaries) != 2 || summaries[0].ID != "gw-r1" || !summaries[0].Active || summaries[0].ActiveGatewayID != "gw-r1" ||
		summaries[0].Kind != "remote" || summaries[0].HostName != "Mac-1" || summaries[0].Platform != "macos" ||
		summaries[1].ID != "gw-r2" || summaries[1].Active {
		t.Fatalf("unexpected GatewaysSummary: %+v", summaries)
	}
}
