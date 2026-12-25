package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/landiscovery"
)

const (
	mdnsDiscoverTimeout    = 650 * time.Millisecond
	reconcileMinInterval   = 5 * time.Second
	routeUpgradeCheckEvery = 30 * time.Second
)

// DiscoverLANGateways browses the local network for PicoClaw Gateways via mDNS.
func (s *AppStore) DiscoverLANGateways(timeout time.Duration) <-chan Result[[]landiscovery.DiscoveredGateway] {
	return asynchronously(func() ([]landiscovery.DiscoveredGateway, error) {
		if timeout <= 0 {
			timeout = mdnsDiscoverTimeout
		}
		discover := s.discoverLANFn()
		if discover == nil {
			return nil, nil
		}
		ctx, cancel := context.WithTimeout(s.ctx, timeout+200*time.Millisecond)
		defer cancel()
		return discover(ctx, timeout)
	})
}

func (s *AppStore) discoverLANFn() func(context.Context, time.Duration) ([]landiscovery.DiscoveredGateway, error) {
	if s.DiscoverLAN != nil {
		return s.DiscoverLAN
	}
	return landiscovery.Discover
}

// ReconcileRoutes runs mDNS LAN discovery to recover from DHCP IP changes,
// reconnect disconnected remote Gateways on the fastest reachable route, and
// automatically upgrade connections on Tailscale/direct/relay back to LAN
// when the device returns to the local network.
func (s *AppStore) ReconcileRoutes(force bool) <-chan Result[int] {
	return asynchronously(func() (int, error) {
		return s.reconcileRoutesSync(force)
	})
}

// StartRouteMonitor runs a gentle periodic check while remote Gateways are
// disconnected or using a non-LAN route so returning to Wi-Fi upgrades to LAN
// automatically even if the OS does not emit a network-change callback.
func (s *AppStore) StartRouteMonitor() {
	s.reconcileMu.Lock()
	if s.monitorStarted {
		s.reconcileMu.Unlock()
		return
	}
	s.monitorStarted = true
	s.reconcileMu.Unlock()

	go func() {
		ticker := time.NewTicker(routeUpgradeCheckEvery)
		defer ticker.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-ticker.C:
				if s.needsRouteUpgrade() {
					_, _ = s.reconcileRoutesSync(false)
				}
			}
		}
	}()
}

func routeKindForURL(rawURL string, routes []protocol.EndpointRoute) protocol.RouteKind {
	if clean, err := protocol.NormalizeRouteURL(rawURL); err == nil {
		for _, r := range routes {
			if r.URL == clean && r.Kind != "" {
				return r.Kind
			}
		}
	}
	return protocol.ClassifyURLRoute(rawURL)
}

func (s *AppStore) needsRouteUpgrade() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, node := range s.nodes {
		if node.ID == "local" || node.ctx.Err() != nil {
			continue
		}
		if !node.Connected {
			return true
		}
		if protocol.RoutePriority(routeKindForURL(node.Endpoint, node.SavedGateway.Routes)) > protocol.RoutePriority(protocol.RouteLAN) {
			return true
		}
	}
	return false
}

type remoteSnapshot struct {
	id        string
	ref       GatewayRef
	endpoint  string
	connected bool
	routes    []protocol.EndpointRoute
}

func remotesNeedDiscovery(remotes []remoteSnapshot) bool {
	for _, r := range remotes {
		if !r.connected {
			return true
		}
		if protocol.RoutePriority(routeKindForURL(r.endpoint, r.routes)) > protocol.RoutePriority(protocol.RouteLAN) {
			return true
		}
	}
	return false
}

func (s *AppStore) reconcileRoutesSync(force bool) (int, error) {
	if s.ctx.Err() != nil {
		return 0, s.ctx.Err()
	}
	s.reconcileMu.Lock()
	if s.reconciling || (!force && !s.lastReconcile.IsZero() && time.Since(s.lastReconcile) < reconcileMinInterval) {
		s.reconcileMu.Unlock()
		return 0, nil
	}
	s.reconciling = true
	s.reconcileMu.Unlock()
	ranDiscovery := false
	defer func() {
		s.reconcileMu.Lock()
		s.reconciling = false
		if ranDiscovery {
			s.lastReconcile = time.Now()
		}
		s.reconcileMu.Unlock()
	}()

	remotes := s.remoteSnapshots()
	if len(remotes) == 0 {
		return 0, nil
	}
	if !force && !remotesNeedDiscovery(remotes) {
		return 0, nil
	}

	// Run one shared mDNS browse for all remote Gateways.
	ranDiscovery = true
	discoveredByID := s.discoverLANMap(mdnsDiscoverTimeout)

	switched := 0
	for _, remote := range remotes {
		if s.ctx.Err() != nil {
			return switched, s.ctx.Err()
		}
		token := ""
		if s.registry != nil {
			var err error
			token, err = s.registry.Token(remote.id)
			if errors.Is(err, ErrSecretNotFound) {
				token, err = "", nil
			}
			if err != nil {
				continue
			}
		}

		mdnsRoutes := discoveredByID[remote.id]
		candidates := protocol.NormalizeRoutes(append(append([]protocol.EndpointRoute(nil), remote.routes...), mdnsRoutes...))
		if len(candidates) == 0 {
			continue
		}

		currentKind := routeKindForURL(remote.endpoint, candidates)

		// Case 1: Disconnected -> race all known + newly discovered LAN routes to reconnect.
		if !remote.connected {
			choice, err := client.ResolveRoute(s.ctx, remote.id, remote.endpoint, token, candidates)
			if err != nil {
				continue
			}
			if _, err := s.switchRemoteRoute(remote.id, choice.Route.URL, token, choice.Info, mdnsRoutes, routeSwitchOptions{
				expectedRef:         remote.ref,
				requireDisconnected: true,
			}); err == nil {
				switched++
			}
			continue
		}

		// Case 2: Connected on a slower/indirect route (Tailscale / Direct / Relay) ->
		// probe LAN routes in the background and silently upgrade back to LAN if reachable,
		// deferring the switch if a chat turn is actively streaming on this Gateway.
		if protocol.RoutePriority(currentKind) > protocol.RoutePriority(protocol.RouteLAN) {
			lanOnly := make([]protocol.EndpointRoute, 0, len(candidates))
			for _, r := range candidates {
				if r.Kind == protocol.RouteLAN && r.URL != remote.endpoint {
					lanOnly = append(lanOnly, r)
				}
			}
			if len(lanOnly) > 0 && !s.hasActiveChatTurn(remote.id) {
				choice, err := client.ResolveRoute(s.ctx, remote.id, "", token, lanOnly)
				if err == nil && choice.Route.URL != remote.endpoint && !s.hasActiveChatTurn(remote.id) {
					if _, err := s.switchRemoteRoute(remote.id, choice.Route.URL, token, choice.Info, mdnsRoutes, routeSwitchOptions{
						expectedRef: remote.ref,
						requireIdle: true,
					}); err == nil {
						switched++
					}
					continue
				}
			}
		}

		// Case 3: Connected on LAN, but mDNS revealed new LAN addresses -> merge into live routes and persist quietly.
		if len(mdnsRoutes) > 0 {
			s.mu.Lock()
			if node := s.nodeLocked(remote.id); node != nil && node.ctx.Err() == nil && node.connection == remote.ref {
				merged := protocol.NormalizeRoutes(append(slices.Clone(node.SavedGateway.AllRoutes()), mdnsRoutes...))
				if !slices.Equal(node.SavedGateway.Routes, merged) {
					node.SavedGateway.Routes = merged
					s.mu.Unlock()
					_ = s.persistGatewayRoutes(remote.id)
				} else {
					s.mu.Unlock()
				}
			} else {
				s.mu.Unlock()
			}
		}
	}
	return switched, nil
}

func (s *AppStore) hasActiveChatTurnLocked(node *gatewayState) bool {
	if node == nil || node.ctx.Err() != nil {
		return false
	}
	if len(node.sending) > 0 {
		return true
	}
	return s.chat != nil && s.chat.gateway == node && (s.chat.running() || s.chat.hasPending())
}

func (s *AppStore) hasActiveChatTurn(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hasActiveChatTurnLocked(s.nodeLocked(id))
}

func (s *AppStore) remoteSnapshots() []remoteSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []remoteSnapshot
	for _, node := range s.nodes {
		if node.ID == "local" || node.ctx.Err() != nil {
			continue
		}
		out = append(out, remoteSnapshot{
			id:        node.ID,
			ref:       node.connection,
			endpoint:  node.Endpoint,
			connected: node.Connected,
			routes:    protocol.NormalizeRoutes(append(node.SavedGateway.AllRoutes(), node.Info.Routes...)),
		})
	}
	return out
}

func (s *AppStore) discoverLANMap(timeout time.Duration) map[string][]protocol.EndpointRoute {
	discover := s.discoverLANFn()
	if discover == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(s.ctx, timeout+200*time.Millisecond)
	defer cancel()
	items, err := discover(ctx, timeout)
	if err != nil || len(items) == 0 {
		return nil
	}
	out := make(map[string][]protocol.EndpointRoute, len(items))
	for _, item := range items {
		for _, u := range item.URLs() {
			out[item.GatewayID] = append(out[item.GatewayID], protocol.EndpointRoute{
				Kind:     protocol.RouteLAN,
				URL:      u,
				Priority: protocol.RoutePriority(protocol.RouteLAN),
			})
		}
	}
	return out
}
