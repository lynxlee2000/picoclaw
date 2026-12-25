package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestResolveRouteFailsOverToReachableCandidate(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()

	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/info" {
			_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "gw-1", HostName: "Studio-Mac"})
			return
		}
		http.NotFound(w, r)
	}))
	defer live.Close()

	choice, err := ResolveRoute(context.Background(), "gw-1", deadURL, "tok", []protocol.EndpointRoute{
		{Kind: protocol.RouteLAN, URL: deadURL},
		{Kind: protocol.RouteTailscale, URL: live.URL},
	})
	if err != nil {
		t.Fatalf("ResolveRoute: %v", err)
	}
	if choice.Route.URL != live.URL || choice.Info.GatewayID != "gw-1" {
		t.Fatalf("unexpected choice: %+v", choice)
	}
}

func TestPairRoutesConsumesOneTimeCodeOnce(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()

	var exchanges atomic.Int32
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/info":
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(protocol.APIErrorBody{Error: "unauthorized"})
		case "/v1/pairing/exchange":
			if exchanges.Add(1) > 1 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(protocol.PairingResult{
				DeviceID:    "dev_1",
				Token:       "tok_secret",
				GatewayInfo: protocol.GatewayInfo{GatewayID: "gw-pair", HostName: "Mac"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer live.Close()

	winner, res, err := PairRoutes(context.Background(), "gw-pair", []protocol.EndpointRoute{
		{Kind: protocol.RouteLAN, URL: deadURL},
		{Kind: protocol.RouteTailscale, URL: live.URL},
	}, protocol.PairingRequest{Code: "ONE-TIME", DeviceName: "iPhone", Platform: "ios"})
	if err != nil {
		t.Fatalf("PairRoutes: %v", err)
	}
	if winner.URL != live.URL || res.Token != "tok_secret" || exchanges.Load() != 1 {
		t.Fatalf("unexpected pair result: winner=%+v res=%+v exchanges=%d", winner, res, exchanges.Load())
	}
}

func TestProbeRoutesMeasuresReachability(t *testing.T) {
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(protocol.APIErrorBody{Error: "unauthorized"})
	}))
	defer live.Close()

	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()

	probes := ProbeRoutes(context.Background(), "", "", []protocol.EndpointRoute{
		{Kind: protocol.RouteLAN, URL: live.URL},
		{Kind: protocol.RouteTailscale, URL: deadURL},
	}, true)
	if len(probes) != 2 {
		t.Fatalf("expected 2 probes, got %d", len(probes))
	}
	byURL := map[string]RouteProbe{}
	for _, p := range probes {
		byURL[p.Route.URL] = p
	}
	if !byURL[live.URL].Reachable {
		t.Fatalf("expected live URL reachable: %+v", byURL[live.URL])
	}
	if byURL[deadURL].Reachable {
		t.Fatalf("expected dead URL unreachable: %+v", byURL[deadURL])
	}
}

func TestPairRoutesPreFiltersMismatchedGatewayID(t *testing.T) {
	var wrongExchanges, rightExchanges atomic.Int32
	wrong := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/info":
			_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "gw-wrong"})
		case "/v1/pairing/exchange":
			wrongExchanges.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
		default:
			http.NotFound(w, r)
		}
	}))
	defer wrong.Close()

	right := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/info":
			_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "gw-right"})
		case "/v1/pairing/exchange":
			rightExchanges.Add(1)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(protocol.PairingResult{
				DeviceID:    "dev_ok",
				Token:       "tok_ok",
				GatewayInfo: protocol.GatewayInfo{GatewayID: "gw-right"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer right.Close()

	winner, res, err := PairRoutes(context.Background(), "gw-right", []protocol.EndpointRoute{
		{Kind: protocol.RouteLAN, URL: wrong.URL},
		{Kind: protocol.RouteTailscale, URL: right.URL},
	}, protocol.PairingRequest{Code: "ONCE", DeviceName: "Phone", Platform: "ios"})
	if err != nil {
		t.Fatalf("PairRoutes: %v", err)
	}
	if winner.URL != right.URL || res.Token != "tok_ok" {
		t.Fatalf("unexpected pair result: winner=%+v res=%+v", winner, res)
	}
	if wrongExchanges.Load() != 0 || rightExchanges.Load() != 1 {
		t.Fatalf("pairing exchange counts wrong=%d right=%d, want 0 and 1", wrongExchanges.Load(), rightExchanges.Load())
	}
}
