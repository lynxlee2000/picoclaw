package controlapi

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/agent"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/gateway"
)

func TestPairingTicketLinkAndDevicePresence(t *testing.T) {
	home := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Gateway.Host = "0.0.0.0"
	cfg.Gateway.Port = 18790
	cfg.Gateway.ControlPlane.Enabled = true
	cfg.Gateway.ControlPlane.AuthRequired = true
	cfg.Agents.Defaults.Workspace = t.TempDir()

	msgBus := bus.NewMessageBus()
	al := agent.NewAgentLoop(cfg, msgBus, testProvider{})
	cp, err := Register(t.Context(), gateway.ControlPlaneOptions{
		Home:                   home,
		ConfigPath:             home + "/config.json",
		PIDToken:               "pid-secret",
		BindHosts:              []string{"192.168.1.25", "100.88.12.3"},
		StartedAt:              time.Now(),
		Agent:                  al,
		SuppressBootstrapToken: true,
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	t.Cleanup(cp.Close)

	srv := httptest.NewServer(cp.Handler)
	t.Cleanup(srv.Close)

	doJSON := func(method, path, token string, body any, want int, out any) {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		req, err := http.NewRequest(method, srv.URL+path, &buf)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s %s = %d, want %d", method, path, res.StatusCode, want)
		}
		if out != nil {
			if err := json.NewDecoder(res.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
	}

	var info protocol.GatewayInfo
	doJSON(http.MethodGet, "/v1/info", "pid-secret", nil, http.StatusOK, &info)
	if len(info.Routes) != 2 || info.Routes[0].Kind != protocol.RouteLAN || info.Routes[1].Kind != protocol.RouteTailscale {
		t.Fatalf("expected LAN + Tailscale routes in /v1/info, got %+v", info.Routes)
	}

	var ticket protocol.PairingTicket
	doJSON(http.MethodPost, "/v1/pairing/tickets", "pid-secret", nil, http.StatusCreated, &ticket)
	if len(ticket.Routes) != 2 || !strings.HasPrefix(ticket.PairLink, "picobot://pair?") {
		t.Fatalf("unexpected pairing ticket: %+v", ticket)
	}
	decoded, err := protocol.DecodePairLink(ticket.PairLink)
	if err != nil || decoded.Code != ticket.Code || len(decoded.Routes) != 2 {
		t.Fatalf("DecodePairLink: %+v err=%v", decoded, err)
	}

	var paired protocol.PairingResult
	doJSON(http.MethodPost, "/v1/pairing/exchange", "", protocol.PairingRequest{
		Code:       ticket.Code,
		DeviceName: "iPhone 17",
		Platform:   "ios",
	}, http.StatusCreated, &paired)

	// Before opening WebSocket, device is offline
	var before []protocol.Device
	doJSON(http.MethodGet, "/v1/auth/devices", "pid-secret", nil, http.StatusOK, &before)
	if len(before) != 1 || before[0].Online {
		t.Fatalf("expected 1 offline device before WS connect, got %+v", before)
	}

	// Open /v1/events WebSocket as the paired device
	h := http.Header{"Authorization": {"Bearer " + paired.Token}}
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/events", h)
	if err != nil {
		t.Fatalf("dial /v1/events: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	var hello protocol.EventFrame
	if err := conn.ReadJSON(&hello); err != nil || hello.Type != "hello" {
		t.Fatalf("read hello: %+v err=%v", hello, err)
	}

	var during []protocol.Device
	doJSON(http.MethodGet, "/v1/auth/devices", "pid-secret", nil, http.StatusOK, &during)
	if len(during) != 1 || !during[0].Online || during[0].ActiveConnections < 1 || during[0].LastIP == "" {
		t.Fatalf("expected online device during WS connection, got %+v", during)
	}
}

func TestShouldAdvertiseInterfaceAddrFiltersVirtualAndProxyInterfaces(t *testing.T) {
	bindAll := netip.MustParseAddr("0.0.0.0")
	cases := []struct {
		name   string
		iface  string
		flags  net.Flags
		prefix string
		want   bool
	}{
		{"wifi-lan", "en0", net.FlagUp | net.FlagBroadcast | net.FlagMulticast, "192.168.1.11/24", true},
		{"tailscale-utun", "utun11", net.FlagUp | net.FlagPointToPoint | net.FlagMulticast, "100.95.113.125/32", true},
		{"clash-fake-ip", "utun9", net.FlagUp | net.FlagPointToPoint | net.FlagMulticast, "198.18.0.1/16", false},
		{"macos-bridge-host", "bridge100", net.FlagUp | net.FlagBroadcast | net.FlagMulticast, "192.168.139.3/23", false},
		{"macos-bridge-netaddr", "bridge104", net.FlagUp | net.FlagBroadcast | net.FlagMulticast, "192.168.107.0/24", false},
		{"docker-bridge", "docker0", net.FlagUp | net.FlagBroadcast | net.FlagMulticast, "172.17.0.1/16", false},
		{"loopback", "lo0", net.FlagUp | net.FlagLoopback, "127.0.0.1/8", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := shouldAdvertiseInterfaceAddr(tc.iface, tc.flags, netip.MustParsePrefix(tc.prefix), bindAll)
			if got != tc.want {
				t.Fatalf("shouldAdvertiseInterfaceAddr(%s, %s) = %v, want %v", tc.iface, tc.prefix, got, tc.want)
			}
		})
	}
}
