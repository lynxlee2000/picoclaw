package protocol

import (
	"strings"
	"testing"
	"time"
)

func TestClassifyHostRoute(t *testing.T) {
	cases := []struct {
		host string
		want RouteKind
	}{
		{"localhost", RouteLocal},
		{"127.0.0.1", RouteLocal},
		{"::1", RouteLocal},
		{"192.168.1.24", RouteLAN},
		{"10.0.0.8", RouteLAN},
		{"172.16.10.2", RouteLAN},
		{"macbook.local", RouteLAN},
		{"100.64.0.1", RouteTailscale},
		{"100.115.92.199", RouteTailscale},
		{"fd7a:115c:a1e0::1234", RouteTailscale},
		{"macbook-pro.tail1234.ts.net", RouteTailscale},
		{"gw.example.com", RouteDirect},
		{"8.8.8.8", RouteDirect},
	}
	for _, tc := range cases {
		if got := ClassifyHostRoute(tc.host); got != tc.want {
			t.Errorf("ClassifyHostRoute(%q) = %q, want %q", tc.host, got, tc.want)
		}
	}
}

func TestNormalizeAndMergeRoutes(t *testing.T) {
	routes := NormalizeRoutes([]EndpointRoute{
		{URL: "https://gw.example.com/"},
		{URL: "http://100.88.1.5:18790"},
		{URL: "http://192.168.1.20:18790"},
		{URL: "http://192.168.1.20:18790/"},
		{URL: "http://[fd7a:115c:a1e0::2]:18790"},
	})
	if len(routes) != 4 {
		t.Fatalf("got %d routes, want 4: %+v", len(routes), routes)
	}
	if routes[0].Kind != RouteLAN || routes[1].Kind != RouteTailscale || routes[1].URL != "http://100.88.1.5:18790" {
		t.Fatalf("unexpected route order: %+v", routes)
	}
	if routes[2].Kind != RouteTailscale || routes[3].Kind != RouteDirect {
		t.Fatalf("unexpected tail routes: %+v", routes)
	}

	existing := []EndpointRoute{
		{Kind: RouteLAN, URL: "http://192.168.1.10:18790"},
		{Kind: RouteDirect, URL: "https://my.home.example", Manual: true},
	}
	incoming := []EndpointRoute{
		{Kind: RouteLAN, URL: "http://192.168.1.25:18790"},
		{Kind: RouteTailscale, URL: "http://100.77.2.3:18790"},
	}
	merged := MergeRoutes(existing, incoming)
	if len(merged) != 3 {
		t.Fatalf("MergeRoutes got %d routes, want 3: %+v", len(merged), merged)
	}
	// Old auto LAN replaced; manual direct preserved; new LAN + Tailscale included.
	if merged[0].URL != "http://192.168.1.25:18790" || merged[1].URL != "http://100.77.2.3:18790" || !merged[2].Manual {
		t.Fatalf("unexpected merged routes: %+v", merged)
	}
}

func TestPairLinkRoundTrip(t *testing.T) {
	exp := time.Now().Add(5 * time.Minute).UTC().Truncate(time.Second)
	ticket := PairingTicket{
		Code:        "TESTCODE123",
		ExpiresAt:   exp,
		Fingerprint: "gw_abc",
		HostName:    "Lee-MacBook-Pro",
		Routes: []EndpointRoute{
			{Kind: RouteLocal, URL: "http://127.0.0.1:18790"},
			{Kind: RouteLAN, URL: "http://192.168.1.23:18790"},
			{Kind: RouteTailscale, URL: "http://100.90.12.3:18790"},
		},
	}
	raw := EncodePairLink(ticket)
	if !strings.HasPrefix(raw, "picobot://pair?") {
		t.Fatalf("unexpected pair link: %q", raw)
	}
	decoded, err := DecodePairLink(raw)
	if err != nil {
		t.Fatalf("DecodePairLink: %v", err)
	}
	if decoded.GatewayID != "gw_abc" || decoded.Name != "Lee-MacBook-Pro" || decoded.Code != "TESTCODE123" {
		t.Fatalf("decoded mismatch: %+v", decoded)
	}
	if !decoded.ExpiresAt.Equal(exp) {
		t.Fatalf("expiry mismatch: got %v want %v", decoded.ExpiresAt, exp)
	}
	if len(decoded.Routes) != 2 || decoded.Routes[0].Kind != RouteLAN || decoded.Routes[1].Kind != RouteTailscale {
		t.Fatalf("expected loopback omitted when remote routes exist, got %+v", decoded.Routes)
	}
}

func TestNormalizeRouteURLStripsDefaultPorts(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"http://example.com:80/", "http://example.com"},
		{"https://gw.example.com:443/api/", "https://gw.example.com/api"},
		{"https://[fd7a:115c:a1e0::1]:443/", "https://[fd7a:115c:a1e0::1]"},
		{"http://example.com:8080/", "http://example.com:8080"},
		{"https://example.com:80/", "https://example.com:80"},
	}
	for _, tc := range cases {
		got, err := NormalizeRouteURL(tc.raw)
		if err != nil || got != tc.want {
			t.Fatalf("NormalizeRouteURL(%q) = (%q, %v), want (%q, nil)", tc.raw, got, err, tc.want)
		}
	}
	deduped := NormalizeRoutes([]EndpointRoute{
		{URL: "https://gw.example.com:443"},
		{URL: "https://gw.example.com/"},
	})
	if len(deduped) != 1 || deduped[0].URL != "https://gw.example.com" {
		t.Fatalf("expected default-port routes to deduplicate, got %+v", deduped)
	}
}
