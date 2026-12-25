package client

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func gatewayIDMatches(expected, actual string) bool {
	if expected == "" || expected == "local" {
		return true
	}
	return actual != "" && strings.EqualFold(actual, expected)
}

func isControlAPIAuthError(err error) bool {
	apiErr, ok := errors.AsType[*APIError](err)
	if !ok {
		return false
	}
	return (apiErr.Status == http.StatusUnauthorized && apiErr.Code == "unauthorized") ||
		(apiErr.Status == http.StatusForbidden && apiErr.Code == "origin_forbidden")
}

func shouldRetryPairCandidate(err error) bool {
	apiErr, ok := errors.AsType[*APIError](err)
	if !ok {
		return true
	}
	return apiErr.Status == http.StatusNotFound ||
		apiErr.Status == http.StatusMethodNotAllowed ||
		apiErr.Status == http.StatusBadGateway ||
		apiErr.Status == http.StatusServiceUnavailable ||
		apiErr.Status == http.StatusGatewayTimeout
}

const (
	routeStaggerDelay = 150 * time.Millisecond
	routeProbeTimeout = 3 * time.Second
)

// RouteProbe reports the live reachability and latency of one Gateway route.
type RouteProbe struct {
	Route     protocol.EndpointRoute
	Reachable bool
	Latency   time.Duration
	Info      protocol.GatewayInfo
	Err       error
}

// RouteChoice is the winning route selected by ResolveRoute.
type RouteChoice struct {
	Route   protocol.EndpointRoute
	Latency time.Duration
	Info    protocol.GatewayInfo
	Client  *GatewayClient
}

func orderCandidateRoutes(preferredURL string, routes []protocol.EndpointRoute) []protocol.EndpointRoute {
	list := append([]protocol.EndpointRoute(nil), routes...)
	if clean, err := protocol.NormalizeRouteURL(preferredURL); err == nil {
		list = append(list, protocol.EndpointRoute{URL: clean})
	}
	list = protocol.NormalizeRoutes(list)
	if clean, err := protocol.NormalizeRouteURL(preferredURL); err == nil {
		for i, r := range list {
			if r.URL == clean && i > 0 {
				// Sticky fast-path: try the last working route first.
				ordered := make([]protocol.EndpointRoute, 0, len(list))
				ordered = append(ordered, r)
				ordered = append(ordered, list[:i]...)
				ordered = append(ordered, list[i+1:]...)
				return ordered
			}
		}
	}
	return list
}

// raceRoutes runs staggered concurrent probes (Happy Eyeballs) across candidates
// and returns the first winning value, canceling the remaining in-flight probes.
func raceRoutes[T any](
	ctx context.Context,
	candidates []protocol.EndpointRoute,
	probe func(context.Context, protocol.EndpointRoute) (T, error),
	preferErr func(error) bool,
) (T, error) {
	var zero T
	if len(candidates) == 0 {
		return zero, errors.New("no valid Gateway routes available")
	}

	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	type attempt struct {
		value T
		err   error
	}
	results := make(chan attempt, len(candidates))

	launch := func(r protocol.EndpointRoute) {
		go func() {
			callCtx, callCancel := context.WithTimeout(probeCtx, routeProbeTimeout)
			defer callCancel()
			value, err := probe(callCtx, r)
			results <- attempt{value: value, err: err}
		}()
	}

	launch(candidates[0])
	started, finished := 1, 0
	var firstErr, preferredErr error

	var timer *time.Timer
	var tick <-chan time.Time
	armTimer := func() {
		if started >= len(candidates) {
			if timer != nil {
				timer.Stop()
				tick = nil
			}
			return
		}
		if timer == nil {
			timer = time.NewTimer(routeStaggerDelay)
		} else {
			timer.Reset(routeStaggerDelay)
		}
		tick = timer.C
	}
	armTimer()
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	for finished < len(candidates) {
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-tick:
			if started < len(candidates) {
				launch(candidates[started])
				started++
				armTimer()
			}
		case res := <-results:
			finished++
			if res.err == nil {
				cancel()
				return res.value, nil
			}
			if firstErr == nil {
				firstErr = res.err
			}
			if preferErr != nil && preferredErr == nil && preferErr(res.err) {
				preferredErr = res.err
			}
			// If all currently in-flight probes failed, launch the next candidate immediately.
			if finished == started && started < len(candidates) {
				launch(candidates[started])
				started++
				armTimer()
			}
		}
	}
	if preferredErr != nil {
		return zero, preferredErr
	}
	if firstErr != nil {
		return zero, firstErr
	}
	return zero, errors.New("no reachable Gateway route")
}

// ResolveRoute picks the fastest reachable route for a Gateway using staggered
// concurrent probing (Happy Eyeballs). The preferredURL gets a head start.
func ResolveRoute(
	ctx context.Context,
	expectedGatewayID, preferredURL, token string,
	routes []protocol.EndpointRoute,
) (RouteChoice, error) {
	candidates := orderCandidateRoutes(preferredURL, routes)
	return raceRoutes(ctx, candidates, func(callCtx context.Context, r protocol.EndpointRoute) (RouteChoice, error) {
		c, err := New(r.URL, token)
		if err != nil {
			return RouteChoice{}, err
		}
		started := time.Now()
		info, err := c.Info(callCtx)
		latency := time.Since(started)
		if err != nil {
			return RouteChoice{}, err
		}
		if !gatewayIDMatches(expectedGatewayID, info.GatewayID) {
			return RouteChoice{}, errors.New("Gateway identity mismatch")
		}
		return RouteChoice{Route: r, Latency: latency, Info: info, Client: c}, nil
	}, func(err error) bool {
		apiErr, ok := errors.AsType[*APIError](err)
		return ok && (apiErr.Status == http.StatusUnauthorized || apiErr.Status == http.StatusForbidden)
	})
}

// ProbeRoutes checks every route concurrently and returns latency and status in route order.
// When allowUnauthorized is true (used by a desktop host probing its own LAN/Tailscale
// listeners where the loopback PID token is rejected), an HTTP 401/403 from the Control API
// still confirms the endpoint is reachable.
func ProbeRoutes(
	ctx context.Context,
	expectedGatewayID, token string,
	routes []protocol.EndpointRoute,
	allowUnauthorized bool,
) []RouteProbe {
	ordered := protocol.NormalizeRoutes(routes)
	out := make([]RouteProbe, len(ordered))
	var wg sync.WaitGroup
	for i, route := range ordered {
		out[i].Route = route
		wg.Go(func() {
			c, err := New(route.URL, token)
			if err != nil {
				out[i].Err = err
				return
			}
			probeCtx, cancel := context.WithTimeout(ctx, routeProbeTimeout)
			defer cancel()
			started := time.Now()
			info, err := c.Info(probeCtx)
			latency := time.Since(started)
			if err != nil {
				if allowUnauthorized && isControlAPIAuthError(err) {
					out[i].Reachable = true
					out[i].Latency = latency
					return
				}
				out[i].Err = err
				return
			}
			if !gatewayIDMatches(expectedGatewayID, info.GatewayID) {
				out[i].Err = errors.New("Gateway identity mismatch")
				return
			}
			out[i].Reachable = true
			out[i].Latency = latency
			out[i].Info = info
		})
	}
	wg.Wait()
	return out
}

// PairRoutes finds the fastest reachable candidate route before exchanging the
// single-use pairing code once.
func PairRoutes(
	ctx context.Context,
	expectedGatewayID string,
	routes []protocol.EndpointRoute,
	req protocol.PairingRequest,
) (protocol.EndpointRoute, protocol.PairingResult, error) {
	remaining := protocol.NormalizeRoutes(routes)
	if len(remaining) == 0 {
		return protocol.EndpointRoute{}, protocol.PairingResult{}, errors.New("no valid Gateway routes available")
	}
	var lastErr error
	for len(remaining) > 0 {
		var winner protocol.EndpointRoute
		if len(remaining) == 1 {
			winner = remaining[0]
		} else {
			var err error
			winner, err = findReachableControlAPI(ctx, expectedGatewayID, remaining)
			if err != nil {
				if lastErr != nil {
					return protocol.EndpointRoute{}, protocol.PairingResult{}, lastErr
				}
				return protocol.EndpointRoute{}, protocol.PairingResult{}, err
			}
		}
		c, err := New(winner.URL, "")
		if err != nil {
			lastErr = err
			remaining = slices.DeleteFunc(remaining, func(r protocol.EndpointRoute) bool { return r.URL == winner.URL })
			continue
		}
		res, err := c.Pair(ctx, req)
		if err != nil {
			if shouldRetryPairCandidate(err) && len(remaining) > 1 && ctx.Err() == nil {
				lastErr = err
				remaining = slices.DeleteFunc(remaining, func(r protocol.EndpointRoute) bool { return r.URL == winner.URL })
				continue
			}
			return protocol.EndpointRoute{}, protocol.PairingResult{}, err
		}
		if !gatewayIDMatches(expectedGatewayID, res.GatewayInfo.GatewayID) {
			return protocol.EndpointRoute{}, protocol.PairingResult{}, errors.New("Gateway fingerprint mismatch")
		}
		return winner, res, nil
	}
	if lastErr != nil {
		return protocol.EndpointRoute{}, protocol.PairingResult{}, lastErr
	}
	return protocol.EndpointRoute{}, protocol.PairingResult{}, errors.New("no reachable Gateway route")
}

// findReachableControlAPI races candidate routes against GET /v1/info.
// A 200 (auth disabled, matching expectedGatewayID) or PicoClaw 401/403
// (auth/origin required) proves the Control API is reachable.
func findReachableControlAPI(ctx context.Context, expectedGatewayID string, candidates []protocol.EndpointRoute) (protocol.EndpointRoute, error) {
	return raceRoutes(ctx, candidates, func(callCtx context.Context, r protocol.EndpointRoute) (protocol.EndpointRoute, error) {
		c, err := New(r.URL, "")
		if err != nil {
			return protocol.EndpointRoute{}, err
		}
		info, err := c.Info(callCtx)
		if err == nil {
			if !gatewayIDMatches(expectedGatewayID, info.GatewayID) {
				return protocol.EndpointRoute{}, errors.New("Gateway identity mismatch")
			}
			return r, nil
		}
		if isControlAPIAuthError(err) {
			return r, nil
		}
		return protocol.EndpointRoute{}, err
	}, nil)
}
