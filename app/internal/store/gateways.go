package store

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

var errStaleRouteSwitch = errors.New("Gateway route switch is stale")

type routeSwitchOptions struct {
	expectedRef         GatewayRef
	requireDisconnected bool
	requireIdle         bool
}

func (s *AppStore) Restore() <-chan Result[struct{}] {
	return action(func() error {
		if s.registry == nil {
			return nil
		}
		items, err := s.registry.List()
		if err != nil || len(items) == 0 {
			return err
		}

		type restoreOutcome struct {
			saved     SavedGateway
			token     string
			client    *client.GatewayClient
			info      protocol.GatewayInfo
			err       error
			skip      bool
			needMDNS  bool
			allRoutes []protocol.EndpointRoute
		}
		outcomes := make([]restoreOutcome, len(items))

		var wg sync.WaitGroup
		for i, item := range items {
			outcomes[i].saved = item
			if item.ID == "local" && !s.LocalAvailable() {
				outcomes[i].skip = true
				continue
			}
			wg.Go(func() {
				if s.ctx.Err() != nil {
					outcomes[i].err = s.ctx.Err()
					return
				}
				token, tokErr := s.registry.Token(item.ID)
				if errors.Is(tokErr, ErrSecretNotFound) {
					token, tokErr = "", nil
				}
				if tokErr != nil {
					outcomes[i].err = tokErr
					return
				}
				outcomes[i].token = token
				if item.ID == "local" {
					c, connErr := s.host.ConnectLocal(s.ctx, token)
					outcomes[i].client = c
					outcomes[i].err = connErr
					return
				}
				routes := item.AllRoutes()
				outcomes[i].allRoutes = routes
				if choice, resolveErr := client.ResolveRoute(s.ctx, item.ID, item.Endpoint, token, routes); resolveErr == nil {
					outcomes[i].client = choice.Client
					outcomes[i].saved.Endpoint = choice.Route.URL
					outcomes[i].saved.Routes = protocol.MergeRoutes(item.Routes, choice.Info.Routes)
					outcomes[i].info = choice.Info
					return
				}
				outcomes[i].needMDNS = true
			})
		}
		wg.Wait()
		if s.ctx.Err() != nil {
			return s.ctx.Err()
		}

		// Share a single mDNS browse across all remote Gateways whose saved routes failed.
		needMDNS := false
		for i := range outcomes {
			if outcomes[i].needMDNS {
				needMDNS = true
				break
			}
		}
		if needMDNS {
			discoveredByID := s.discoverLANMap(mdnsDiscoverTimeout)
			var retryWG sync.WaitGroup
			for i := range outcomes {
				if !outcomes[i].needMDNS {
					continue
				}
				retryWG.Go(func() {
					if s.ctx.Err() != nil {
						outcomes[i].err = s.ctx.Err()
						return
					}
					item := outcomes[i].saved
					token := outcomes[i].token
					if discovered := discoveredByID[item.ID]; len(discovered) > 0 {
						merged := protocol.NormalizeRoutes(append(outcomes[i].allRoutes, discovered...))
						if choice, mdnsErr := client.ResolveRoute(s.ctx, item.ID, "", token, discovered); mdnsErr == nil {
							outcomes[i].client = choice.Client
							outcomes[i].saved.Endpoint = choice.Route.URL
							outcomes[i].saved.Routes = protocol.MergeRoutes(merged, choice.Info.Routes)
							outcomes[i].info = choice.Info
							return
						}
					}
					c, newErr := client.New(item.Endpoint, token)
					outcomes[i].client = c
					outcomes[i].err = newErr
				})
			}
			retryWG.Wait()
		}

		var result error
		for i := range outcomes {
			if s.ctx.Err() != nil {
				return s.ctx.Err()
			}
			out := &outcomes[i]
			if out.skip {
				continue
			}
			if out.err != nil {
				result = errors.Join(result, fmt.Errorf("restore %s: %w", out.saved.Name, out.err))
				continue
			}
			saved := out.saved
			saved.Endpoint = out.client.URL()
			saved.Routes = saved.AllRoutes()

			var installErr error
			installed := false
			s.gatewayMu.Lock()
			if err := s.ctx.Err(); err != nil {
				s.gatewayMu.Unlock()
				return err
			}
			currentItems, listErr := s.registry.List()
			if listErr != nil {
				installErr = listErr
			} else if regIdx := slices.IndexFunc(currentItems, func(x SavedGateway) bool { return x.ID == saved.ID }); regIdx >= 0 {
				orig := currentItems[regIdx]
				s.mu.Lock()
				existing := s.nodeLocked(saved.ID)
				occupied := existing != nil && existing.connection.Available()
				if !occupied {
					installErr = s.installGatewayLocked(saved, out.client, out.info, false)
					installed = installErr == nil
				}
				s.mu.Unlock()
				if installed && (saved.Endpoint != orig.Endpoint || !slices.Equal(saved.Routes, orig.Routes)) {
					_ = s.registry.SaveMetadata(saved)
				}
			}
			s.gatewayMu.Unlock()

			if installed {
				s.notify()
			}
			if installErr != nil {
				result = errors.Join(result, fmt.Errorf("restore %s: %w", saved.Name, installErr))
			}
		}
		return result
	})
}

func (s *AppStore) LocalAvailable() bool { return s.host != nil && s.host.LocalAvailable() }

func (s *AppStore) ConnectLocal(savedToken ...string) <-chan Result[SavedGateway] {
	return asynchronously(func() (SavedGateway, error) {
		if !s.LocalAvailable() {
			return SavedGateway{}, errors.ErrUnsupported
		}
		token := ""
		if len(savedToken) != 0 {
			token = savedToken[0]
		} else if s.registry != nil {
			var err error
			token, err = s.registry.Token("local")
			if err != nil && !errors.Is(err, ErrSecretNotFound) {
				return SavedGateway{}, err
			}
		}
		c, err := s.host.ConnectLocal(s.ctx, token)
		if err != nil {
			return SavedGateway{}, err
		}
		info, err := c.Info(s.ctx)
		if err != nil {
			return SavedGateway{}, err
		}
		saved := SavedGateway{
			ID:       "local",
			Name:     gatewayDisplayName(info, "Local Gateway"),
			Endpoint: c.URL(),
			Routes:   protocol.MergeRoutes(s.savedRoutes("local"), info.Routes),
		}
		return saved, s.saveGateway(saved, token, c, info, false)
	})
}

func gatewayDisplayName(info protocol.GatewayInfo, fallback string) string {
	if info.HostName != "" && (info.OwnerName == "" || info.OwnerName == "Owner") {
		return info.HostName
	}
	return firstText(info.OwnerName, info.HostName, fallback)
}

func (s *AppStore) ConnectRemote(endpoint, token string) <-chan Result[SavedGateway] {
	return asynchronously(func() (SavedGateway, error) {
		return s.connectRemote(endpoint, token, protocol.GatewayInfo{}, nil, true)
	})
}

func (s *AppStore) PairWithCode(endpoint string, request protocol.PairingRequest) <-chan Result[SavedGateway] {
	return s.PairWithRoutes("", []protocol.EndpointRoute{{URL: endpoint}}, request)
}

// PairWithRoutes races the candidate routes to find a reachable Control API,
// exchanges the single-use code once, and persists all routes for future failover.
func (s *AppStore) PairWithRoutes(expectedGatewayID string, routes []protocol.EndpointRoute, request protocol.PairingRequest) <-chan Result[SavedGateway] {
	return asynchronously(func() (SavedGateway, error) {
		winner, pair, err := client.PairRoutes(s.ctx, expectedGatewayID, routes, request)
		if err != nil {
			return SavedGateway{}, err
		}
		combined := protocol.NormalizeRoutes(append(append([]protocol.EndpointRoute(nil), routes...), pair.GatewayInfo.Routes...))
		return s.connectRemote(winner.URL, pair.Token, pair.GatewayInfo, combined, true)
	})
}

// PairWithLink decodes a picobot://pair URI and pairs across all advertised routes.
func (s *AppStore) PairWithLink(rawLink, deviceName, platform string) <-chan Result[SavedGateway] {
	return asynchronously(func() (SavedGateway, error) {
		link, err := protocol.DecodePairLink(rawLink)
		if err != nil {
			return SavedGateway{}, err
		}
		winner, pair, err := client.PairRoutes(s.ctx, link.GatewayID, link.Routes, protocol.PairingRequest{
			Code:       link.Code,
			DeviceName: deviceName,
			Platform:   platform,
		})
		if err != nil {
			return SavedGateway{}, err
		}
		info := pair.GatewayInfo
		if info.HostName == "" && link.Name != "" {
			info.HostName = link.Name
		}
		combined := protocol.NormalizeRoutes(append(append([]protocol.EndpointRoute(nil), link.Routes...), info.Routes...))
		return s.connectRemote(winner.URL, pair.Token, info, combined, true)
	})
}

func (s *AppStore) connectRemote(endpoint, token string, info protocol.GatewayInfo, extraRoutes []protocol.EndpointRoute, activate bool) (SavedGateway, error) {
	c, err := client.New(endpoint, token)
	if err != nil {
		return SavedGateway{}, err
	}
	if info.GatewayID == "" {
		info, err = c.Info(s.ctx)
		if err != nil {
			return SavedGateway{}, err
		}
	}
	if info.GatewayID == "" || info.GatewayID == "local" {
		return SavedGateway{}, errors.New("Gateway returned an invalid ID")
	}
	existing := s.savedRoutes(info.GatewayID)
	merged := protocol.MergeRoutes(existing, info.Routes)
	if len(extraRoutes) > 0 {
		merged = protocol.NormalizeRoutes(append(merged, extraRoutes...))
	}
	merged = protocol.NormalizeRoutes(append(merged, protocol.EndpointRoute{URL: c.URL()}))
	saved := SavedGateway{
		ID:       info.GatewayID,
		Name:     gatewayDisplayName(info, c.URL()),
		Endpoint: c.URL(),
		Routes:   merged,
	}
	if err := s.saveGateway(saved, token, c, info, activate); err != nil {
		return SavedGateway{}, err
	}
	return saved, nil
}

func (s *AppStore) savedRoutes(id string) []protocol.EndpointRoute {
	s.mu.Lock()
	if node := s.nodeLocked(id); node != nil {
		routes := slices.Clone(node.SavedGateway.Routes)
		s.mu.Unlock()
		return routes
	}
	s.mu.Unlock()
	if s.registry != nil {
		if items, err := s.registry.List(); err == nil {
			for _, item := range items {
				if item.ID == id {
					return item.Routes
				}
			}
		}
	}
	return nil
}

func (s *AppStore) checkRouteSwitchLocked(node *gatewayState, opts routeSwitchOptions) error {
	if node == nil || node.ctx.Err() != nil {
		return errGatewayDisconnected
	}
	if opts.expectedRef.Available() && node.connection != opts.expectedRef {
		return errStaleRouteSwitch
	}
	if opts.requireDisconnected && node.Connected {
		return errStaleRouteSwitch
	}
	if opts.requireIdle && s.hasActiveChatTurnLocked(node) {
		return errStaleRouteSwitch
	}
	return nil
}

func buildSwitchedGateway(node *gatewayState, endpoint string, info protocol.GatewayInfo, extraRoutes []protocol.EndpointRoute) SavedGateway {
	merged := protocol.MergeRoutes(slices.Clone(node.SavedGateway.Routes), info.Routes)
	if len(extraRoutes) > 0 {
		merged = protocol.NormalizeRoutes(append(merged, extraRoutes...))
	}
	merged = protocol.NormalizeRoutes(append(merged, protocol.EndpointRoute{URL: endpoint}))
	return SavedGateway{
		ID:       node.ID,
		Name:     gatewayDisplayName(info, endpoint),
		Endpoint: endpoint,
		Routes:   merged,
	}
}

func (s *AppStore) switchRemoteRoute(expectedID, endpoint, token string, info protocol.GatewayInfo, extraRoutes []protocol.EndpointRoute, opts routeSwitchOptions) (SavedGateway, error) {
	if expectedID == "" || expectedID == "local" {
		return SavedGateway{}, errors.ErrUnsupported
	}
	s.mu.Lock()
	if err := s.checkRouteSwitchLocked(s.nodeLocked(expectedID), opts); err != nil {
		s.mu.Unlock()
		return SavedGateway{}, err
	}
	s.mu.Unlock()

	c, err := client.New(endpoint, token)
	if err != nil {
		return SavedGateway{}, err
	}
	if info.GatewayID == "" {
		info, err = c.Info(s.ctx)
		if err != nil {
			return SavedGateway{}, err
		}
	}
	if info.GatewayID == "" || !strings.EqualFold(info.GatewayID, expectedID) {
		return SavedGateway{}, errors.New("Gateway identity mismatch")
	}

	s.gatewayMu.Lock()
	if err := s.ctx.Err(); err != nil {
		s.gatewayMu.Unlock()
		return SavedGateway{}, err
	}
	s.mu.Lock()
	node := s.nodeLocked(expectedID)
	if err := s.checkRouteSwitchLocked(node, opts); err != nil {
		s.mu.Unlock()
		s.gatewayMu.Unlock()
		return SavedGateway{}, err
	}
	prevSaved := node.SavedGateway
	prevSaved.Routes = slices.Clone(prevSaved.Routes)
	saved := buildSwitchedGateway(node, c.URL(), info, extraRoutes)
	s.mu.Unlock()

	if s.registry != nil {
		if err := s.registry.SaveMetadata(saved); err != nil {
			s.gatewayMu.Unlock()
			return SavedGateway{}, err
		}
	}

	s.mu.Lock()
	node = s.nodeLocked(expectedID)
	if err := s.checkRouteSwitchLocked(node, opts); err != nil {
		s.mu.Unlock()
		if s.registry != nil {
			_ = s.registry.SaveMetadata(prevSaved)
		}
		s.gatewayMu.Unlock()
		return SavedGateway{}, err
	}
	saved = buildSwitchedGateway(node, c.URL(), info, extraRoutes)
	err = s.installGatewayLocked(saved, c, info, false)
	s.mu.Unlock()
	s.gatewayMu.Unlock()
	if err != nil {
		return SavedGateway{}, err
	}
	s.notify()
	return saved, nil
}

func (s *AppStore) persistGatewayRoutes(id string) error {
	if s.registry == nil || id == "" {
		return nil
	}
	s.gatewayMu.Lock()
	defer s.gatewayMu.Unlock()
	return s.persistGatewayRoutesLocked(id)
}

func (s *AppStore) persistGatewayRoutesLocked(id string) error {
	if s.registry == nil || id == "" {
		return nil
	}
	if err := s.ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	node := s.nodeLocked(id)
	if node == nil || node.ctx.Err() != nil {
		s.mu.Unlock()
		return errGatewayDisconnected
	}
	saved := node.SavedGateway
	saved.Routes = slices.Clone(saved.Routes)
	s.mu.Unlock()
	return s.registry.SaveMetadata(saved)
}

// SwitchGateway makes another installed Gateway active and opens its main chat.
func (s *AppStore) SwitchGateway(id string) error {
	return s.OpenMainChat(id)
}

// ProbeGatewayRoutes probes all known routes for a Gateway concurrently.
func (s *AppStore) ProbeGatewayRoutes(id string) <-chan Result[[]client.RouteProbe] {
	return asynchronously(func() ([]client.RouteProbe, error) {
		node, err := s.gateway(id)
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		routes := protocol.NormalizeRoutes(append(node.SavedGateway.AllRoutes(), node.Info.Routes...))
		expectedID := node.Info.GatewayID
		if expectedID == "" && id != "local" {
			expectedID = id
		}
		s.mu.Unlock()
		token := ""
		if s.registry != nil {
			token, _ = s.registry.Token(id)
		}
		return client.ProbeRoutes(node.ctx, expectedID, token, routes, id == "local"), nil
	})
}

// AutoSwitchRoute races all known routes of a remote Gateway and switches to the fastest reachable one.
func (s *AppStore) AutoSwitchRoute(id string) <-chan Result[SavedGateway] {
	return asynchronously(func() (SavedGateway, error) {
		if id == "local" {
			return SavedGateway{}, errors.ErrUnsupported
		}
		node, err := s.gateway(id)
		if err != nil {
			return SavedGateway{}, err
		}
		s.mu.Lock()
		routes := protocol.NormalizeRoutes(append(node.SavedGateway.AllRoutes(), node.Info.Routes...))
		preferred := node.Endpoint
		expectedRef := node.connection
		s.mu.Unlock()
		token := ""
		if s.registry != nil {
			token, err = s.registry.Token(id)
			if errors.Is(err, ErrSecretNotFound) {
				token, err = "", nil
			}
			if err != nil {
				return SavedGateway{}, err
			}
		}
		choice, err := client.ResolveRoute(s.ctx, id, preferred, token, routes)
		if err != nil {
			return SavedGateway{}, err
		}
		return s.switchRemoteRoute(id, choice.Route.URL, token, choice.Info, nil, routeSwitchOptions{expectedRef: expectedRef})
	})
}

// SelectGatewayRoute switches a remote Gateway to a specific route URL.
func (s *AppStore) SelectGatewayRoute(id, rawURL string) <-chan Result[SavedGateway] {
	return asynchronously(func() (SavedGateway, error) {
		if id == "local" {
			return SavedGateway{}, errors.ErrUnsupported
		}
		node, err := s.gateway(id)
		if err != nil {
			return SavedGateway{}, err
		}
		s.mu.Lock()
		expectedRef := node.connection
		s.mu.Unlock()
		cleanURL, err := protocol.NormalizeRouteURL(rawURL)
		if err != nil {
			return SavedGateway{}, err
		}
		token := ""
		if s.registry != nil {
			token, err = s.registry.Token(id)
			if errors.Is(err, ErrSecretNotFound) {
				token, err = "", nil
			}
			if err != nil {
				return SavedGateway{}, err
			}
		}
		return s.switchRemoteRoute(id, cleanURL, token, protocol.GatewayInfo{}, nil, routeSwitchOptions{expectedRef: expectedRef})
	})
}

// AddGatewayRoute saves a manual route (e.g. Tailscale MagicDNS or custom domain) for a Gateway.
func (s *AppStore) AddGatewayRoute(id string, route protocol.EndpointRoute) <-chan Result[SavedGateway] {
	return asynchronously(func() (SavedGateway, error) {
		cleanURL, err := protocol.NormalizeRouteURL(route.URL)
		if err != nil {
			return SavedGateway{}, err
		}
		route.URL = cleanURL
		route.Manual = true
		if route.Kind == "" {
			route.Kind = protocol.ClassifyURLRoute(cleanURL)
		}
		if route.Priority <= 0 {
			route.Priority = protocol.RoutePriority(route.Kind)
		}
		s.gatewayMu.Lock()
		if err := s.ctx.Err(); err != nil {
			s.gatewayMu.Unlock()
			return SavedGateway{}, err
		}
		s.mu.Lock()
		node := s.nodeLocked(id)
		if node == nil || node.ctx.Err() != nil {
			s.mu.Unlock()
			s.gatewayMu.Unlock()
			return SavedGateway{}, errGatewayDisconnected
		}
		prevRoutes := slices.Clone(node.SavedGateway.Routes)
		node.SavedGateway.Routes = protocol.NormalizeRoutes(append(node.SavedGateway.AllRoutes(), route))
		saved := node.SavedGateway
		saved.Routes = slices.Clone(saved.Routes)
		s.mu.Unlock()
		if err := s.persistGatewayRoutesLocked(id); err != nil {
			s.mu.Lock()
			if cur := s.nodeLocked(id); cur == node && cur.ctx.Err() == nil {
				cur.SavedGateway.Routes = prevRoutes
			}
			s.mu.Unlock()
			s.gatewayMu.Unlock()
			return SavedGateway{}, err
		}
		s.gatewayMu.Unlock()
		s.notify()
		return saved, nil
	})
}

// RemoveGatewayRoute removes a manual route from a Gateway.
func (s *AppStore) RemoveGatewayRoute(id, rawURL string) <-chan Result[SavedGateway] {
	return asynchronously(func() (SavedGateway, error) {
		cleanURL, err := protocol.NormalizeRouteURL(rawURL)
		if err != nil {
			return SavedGateway{}, err
		}
		s.gatewayMu.Lock()
		if err := s.ctx.Err(); err != nil {
			s.gatewayMu.Unlock()
			return SavedGateway{}, err
		}
		s.mu.Lock()
		node := s.nodeLocked(id)
		if node == nil || node.ctx.Err() != nil {
			s.mu.Unlock()
			s.gatewayMu.Unlock()
			return SavedGateway{}, errGatewayDisconnected
		}
		if node.Endpoint == cleanURL {
			s.mu.Unlock()
			s.gatewayMu.Unlock()
			return SavedGateway{}, errors.New("cannot remove the active route")
		}
		prevRoutes := slices.Clone(node.SavedGateway.Routes)
		node.SavedGateway.Routes = slices.DeleteFunc(slices.Clone(node.SavedGateway.Routes), func(r protocol.EndpointRoute) bool {
			return r.URL == cleanURL
		})
		saved := node.SavedGateway
		saved.Routes = slices.Clone(saved.Routes)
		s.mu.Unlock()
		if err := s.persistGatewayRoutesLocked(id); err != nil {
			s.mu.Lock()
			if cur := s.nodeLocked(id); cur == node && cur.ctx.Err() == nil {
				cur.SavedGateway.Routes = prevRoutes
			}
			s.mu.Unlock()
			s.gatewayMu.Unlock()
			return SavedGateway{}, err
		}
		s.gatewayMu.Unlock()
		s.notify()
		return saved, nil
	})
}

func (s *AppStore) saveGateway(saved SavedGateway, token string, c *client.GatewayClient, info protocol.GatewayInfo, activate bool) error {
	s.gatewayMu.Lock()
	err := s.ctx.Err()
	if err == nil && s.registry != nil {
		err = s.registry.Save(saved, token)
	}
	if err == nil {
		s.mu.Lock()
		err = s.installGatewayLocked(saved, c, info, activate)
		s.mu.Unlock()
	}
	s.gatewayMu.Unlock()
	if err == nil {
		s.notify()
	}
	return err
}

func (s *AppStore) installGatewayLocked(saved SavedGateway, c *client.GatewayClient, info protocol.GatewayInfo, activate bool) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(s.ctx)
	node := &gatewayState{GatewayNode: GatewayNode{SavedGateway: saved, Info: info}, client: c, ctx: ctx, cancel: cancel}
	s.connectionSeq++
	endpoint, _ := url.Parse(c.URL())
	node.connection = GatewayRef{ID: saved.ID, Host: endpoint.Host, generation: s.connectionSeq}
	index := s.nodeIndex(saved.ID)
	if index >= 0 {
		previous := s.nodes[index]
		node.Sessions, node.Feed, node.Approvals = previous.Sessions, previous.Feed, previous.Approvals
		previous.cancel()
		s.nodes[index] = node
		node.sending = previous.sending
		previous.sending = nil
		node.retries, previous.retries = previous.retries, nil
		for _, chat := range node.sending {
			chat.gateway = node
			s.attachChatLocked(chat)
		}
		if s.chat != nil && s.chat.gateway == previous {
			s.chat.gateway = node
			s.chat.stopHistory()
			s.attachChatLocked(s.chat)
			if s.chat.stream == nil {
				s.requestHistoryLocked(s.chat, historyRefresh)
			}
		}
	} else {
		s.nodes = append(s.nodes, node)
	}
	if activate || s.activeID == "" {
		s.activeID = saved.ID
	}
	stream := c.Events(ctx, func(frame protocol.EventFrame) {
		s.applyEventFrame(node, frame)
	}, func(err error) {
		s.mu.Lock()
		if node.ctx.Err() != nil {
			s.mu.Unlock()
			return
		}
		node.Connected, node.Error = err == nil, err
		s.mu.Unlock()
		s.notify()
	})
	s.pool.Upsert(saved.ID, &client.Entry{ID: saved.ID, Client: c, Events: stream})
	return nil
}

func (s *AppStore) DisconnectGateway(id string) <-chan Result[struct{}] {
	return action(func() error {
		s.gatewayMu.Lock()
		if s.registry != nil {
			if err := s.registry.Remove(id); err != nil {
				s.gatewayMu.Unlock()
				return err
			}
		}
		s.mu.Lock()
		if index := s.nodeIndex(id); index >= 0 {
			for _, chat := range s.nodes[index].sending {
				chat.close()
			}
			s.nodes[index].cancel()
			s.nodes = slices.Delete(s.nodes, index, index+1)
		}
		s.pool.Remove(id)
		s.retired = append(s.retired, RetiredConversation{Gateway: id})
		if s.activeID == id {
			s.closeChatLocked()
			s.activeID = ""
			if len(s.nodes) != 0 {
				s.activeID = s.nodes[0].ID
			}
		}
		s.details = slices.DeleteFunc(s.details, func(route *detailState) bool {
			if route.GatewayID == id {
				route.cancel()
				return true
			}
			return false
		})
		s.mu.Unlock()
		s.gatewayMu.Unlock()
		s.notify()
		return nil
	})
}

func (s *AppStore) Close() {
	s.cancel()
	s.mu.Lock()
	s.closeChatLocked()
	for _, node := range s.nodes {
		for _, chat := range node.sending {
			chat.close()
		}
		clear(node.sending)
		clear(node.retries)
	}
	s.pool.Close()
	s.mu.Unlock()
}

func (s *AppStore) ReconnectAll() {
	s.mu.Lock()
	s.pool.ReconnectAll()
	for _, node := range s.nodes {
		for _, chat := range node.sending {
			if chat.stream != nil {
				chat.stream.Reconnect()
			}
		}
	}
	if s.chat != nil && s.chat.stream != nil {
		s.chat.connected = false
		s.chat.pauseTurn()
		s.chat.stream.Reconnect()
	}
	s.mu.Unlock()
	s.notify()
}

// EnsureConnected reconnects only streams that are currently disconnected,
// preserving healthy streaming turns when the window regains focus.
func (s *AppStore) EnsureConnected() {
	s.mu.Lock()
	s.pool.EnsureConnected()
	changed := false
	needLocalRestart := false
	for _, node := range s.nodes {
		if node.ID == "local" && !node.Connected && s.LocalAvailable() && !s.localConnecting {
			s.localConnecting = true
			needLocalRestart = true
		}
		for _, chat := range node.sending {
			if chat.stream != nil && !chat.stream.Connected() {
				chat.stream.Reconnect()
			}
		}
	}
	if s.chat != nil && s.chat.stream != nil && !s.chat.stream.Connected() {
		s.chat.connected = false
		s.chat.pauseTurn()
		s.chat.stream.Reconnect()
		changed = true
	}
	s.mu.Unlock()
	if needLocalRestart {
		// If desktop PicoBot previously attached to an external/dev Gateway that later exited,
		// re-attach or start the embedded local Gateway cleanly in the background.
		go func() {
			defer func() {
				s.mu.Lock()
				s.localConnecting = false
				s.mu.Unlock()
			}()
			<-s.ConnectLocal()
		}()
	}
	if changed {
		s.notify()
	}
}

func (s *AppStore) nodeIndex(id string) int {
	return slices.IndexFunc(s.nodes, func(n *gatewayState) bool { return n.ID == id })
}

func (s *AppStore) nodeLocked(id string) *gatewayState {
	if index := s.nodeIndex(id); index >= 0 {
		return s.nodes[index]
	}
	return nil
}

// GatewayRef identifies one installed connection. The same saved Gateway
// may be reconnected with a different endpoint or credentials.
type GatewayRef struct {
	ID, Host   string
	generation uint64
}

func (g GatewayRef) Available() bool { return g.generation != 0 }

// Bind work to both its owner (a view or a recording) and the selected
// connection. Never redirect an in-flight request to a replacement Gateway.
func (s *AppStore) connection(ctx context.Context, ref GatewayRef) (*client.GatewayClient, context.Context, context.CancelFunc, error) {
	node, err := s.gateway(ref.ID)
	if err != nil || node.connection != ref || !ref.Available() {
		return nil, nil, nil, errGatewayDisconnected
	}
	work, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(node.ctx, cancel)
	return node.client, work, func() { stop(); cancel() }, nil
}

// dispatchUI invokes fn on the UI thread (or directly when no Dispatcher is set)
// as long as the caller context and store are still active.
func (s *AppStore) dispatchUI(ctx context.Context, fn func()) {
	deliver := func() {
		if ctx.Err() != nil || s.ctx.Err() != nil {
			return
		}
		fn()
	}
	if dispatch := s.dispatchFn(); dispatch != nil {
		dispatch(deliver)
	} else {
		deliver()
	}
}

// dispatchResult checks cancellation on the UI thread as well. A view can
// close or switch sessions while a callback waits in the window queue.
// When onDisconnected is provided and ref has disconnected or changed generation
// while ctx is still active, onDisconnected runs instead of apply so callers
// can release busy/loading state without applying stale results.
func (s *AppStore) dispatchResult(ctx context.Context, ref GatewayRef, apply func(), onDisconnected ...func()) {
	deliver := func() {
		if ctx.Err() != nil || s.ctx.Err() != nil {
			return
		}
		current, err := s.gateway(ref.ID)
		if err == nil && current.connection == ref {
			apply()
			return
		}
		for _, fallback := range onDisconnected {
			if fallback != nil {
				fallback()
			}
		}
	}
	if dispatch := s.dispatchFn(); dispatch != nil {
		dispatch(deliver)
	} else {
		deliver()
	}
}

var errGatewayDisconnected = errors.New("Gateway is disconnected")

func (s *AppStore) gateway(id string) (*gatewayState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	node := s.nodeLocked(id)
	if node == nil || node.ctx.Err() != nil {
		return nil, errGatewayDisconnected
	}
	return node, nil
}

func (s *AppStore) CreatePairingTicket(id string) <-chan Result[protocol.PairingTicket] {
	return asynchronously(func() (protocol.PairingTicket, error) {
		node, err := s.gateway(id)
		if err != nil {
			return protocol.PairingTicket{}, err
		}
		return node.client.CreatePairingTicket(node.ctx)
	})
}

func (s *AppStore) LoadDevices(id string) <-chan Result[[]protocol.Device] {
	return asynchronously(func() ([]protocol.Device, error) {
		node, err := s.gateway(id)
		if err != nil {
			return nil, err
		}
		return node.client.ListDevices(node.ctx)
	})
}

func (s *AppStore) RevokeDevice(id, deviceID string) <-chan Result[struct{}] {
	return action(func() error {
		node, err := s.gateway(id)
		if err != nil {
			return err
		}
		return node.client.RevokeDevice(node.ctx, deviceID)
	})
}

// ResolveApproval binds the decision to the chat and connection visible at
// click time. A stale prompt must not follow a selection or connection change.
func (s *AppStore) ResolveApproval(ref GatewayRef, token string, approve bool) <-chan Result[struct{}] {
	s.mu.Lock()
	node := s.nodeLocked(ref.ID)
	chat := s.chat
	valid := node != nil && node.connection == ref && chat != nil && chat.gateway == node && chat.hasApproval(token)
	s.mu.Unlock()
	return action(func() error {
		if !valid {
			return errors.New("approval is no longer active in this conversation")
		}
		if err := node.client.ResolveApproval(node.ctx, token, approve); err != nil {
			return err
		}
		status := "denied"
		if approve {
			status = "approved"
		}
		s.mu.Lock()
		if node.ctx.Err() == nil {
			s.resolveApprovalLocked(node, token, status)
		}
		s.mu.Unlock()
		s.notify()
		return nil
	})
}
