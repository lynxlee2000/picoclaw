package store

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (s *AppStore) Restore() <-chan Result[struct{}] {
	return action(func() error {
		if s.registry == nil {
			return nil
		}
		items, err := s.registry.List()
		if err != nil {
			return err
		}
		var result error
		for _, saved := range items {
			if s.ctx.Err() != nil {
				return s.ctx.Err()
			}
			token, err := s.registry.Token(saved.ID)
			if errors.Is(err, ErrSecretNotFound) {
				err = nil
			}
			var c *client.GatewayClient
			switch {
			case err != nil:
			case saved.ID == "local" && !s.LocalAvailable():
				continue
			case saved.ID == "local":
				c, err = s.host.ConnectLocal(s.ctx, token)
			default:
				c, err = client.New(saved.Endpoint, token)
			}
			if err == nil {
				saved.Endpoint = c.URL()
				s.gatewayMu.Lock()
				err = s.installGateway(saved, c, protocol.GatewayInfo{})
				s.gatewayMu.Unlock()
				s.notify()
			}
			if err != nil {
				result = errors.Join(result, fmt.Errorf("restore %s: %w", saved.Name, err))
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
		saved := SavedGateway{ID: "local", Name: firstText(info.OwnerName, "Local Gateway"), Endpoint: c.URL()}
		return saved, s.saveGateway(saved, token, c, info)
	})
}

func (s *AppStore) ConnectRemote(endpoint, token string) <-chan Result[SavedGateway] {
	return asynchronously(func() (SavedGateway, error) {
		return s.connectRemote(endpoint, token, protocol.GatewayInfo{})
	})
}

func (s *AppStore) PairWithCode(endpoint string, request protocol.PairingRequest) <-chan Result[SavedGateway] {
	return asynchronously(func() (SavedGateway, error) {
		c, err := client.New(endpoint, "")
		if err != nil {
			return SavedGateway{}, err
		}
		pair, err := c.Pair(s.ctx, request)
		if err != nil {
			return SavedGateway{}, err
		}
		return s.connectRemote(endpoint, pair.Token, pair.GatewayInfo)
	})
}

func (s *AppStore) connectRemote(endpoint, token string, info protocol.GatewayInfo) (SavedGateway, error) {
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
	saved := SavedGateway{ID: info.GatewayID, Name: firstText(info.OwnerName, c.URL()), Endpoint: c.URL()}
	return saved, s.saveGateway(saved, token, c, info)
}

func (s *AppStore) saveGateway(saved SavedGateway, token string, c *client.GatewayClient, info protocol.GatewayInfo) error {
	s.gatewayMu.Lock()
	err := s.ctx.Err()
	if err == nil && s.registry != nil {
		err = s.registry.Save(saved, token)
	}
	if err == nil {
		err = s.installGateway(saved, c, info)
	}
	s.gatewayMu.Unlock()
	if err == nil {
		s.notify()
	}
	return err
}

func (s *AppStore) installGateway(saved SavedGateway, c *client.GatewayClient, info protocol.GatewayInfo) error {
	s.mu.Lock()
	defer s.mu.Unlock()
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
	if s.activeID == "" {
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
	for _, node := range s.nodes {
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

// dispatchResult checks cancellation on the UI thread as well. A view can
// close or switch sessions while a callback waits in the window queue.
func (s *AppStore) dispatchResult(ctx context.Context, ref GatewayRef, apply func()) {
	deliver := func() {
		if ctx.Err() != nil || s.ctx.Err() != nil {
			return
		}
		current, err := s.gateway(ref.ID)
		if err == nil && current.connection == ref {
			apply()
		}
	}
	if s.Dispatch != nil {
		s.Dispatch(deliver)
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
