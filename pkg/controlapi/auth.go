package controlapi

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/fileutil"
)

type deviceRecord struct {
	protocol.Device
	Hash         string `json:"token_hash"`
	PushToken    string `json:"push_token,omitempty"`
	PushProvider string `json:"push_provider,omitempty"`
}

func (s *deviceStore) updatePush(id, provider, token string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for index, device := range s.devices {
		if device.ID == id && device.RevokedAt == nil {
			records := slices.Clone(s.devices)
			records[index].PushProvider, records[index].PushToken = provider, token
			return true, s.save(records)
		}
	}
	return false, nil
}

type deviceStore struct {
	mu          sync.Mutex
	path        string
	devices     []deviceRecord
	connections map[string]map[uint64]func()
	next        uint64
}

func openDevices(path string) (*deviceStore, error) {
	s := &deviceStore{path: path, connections: make(map[string]map[uint64]func())}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &s.devices); err != nil {
		return nil, err
	}
	return s, nil
}

func tokenHash(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

func equalSecret(given, expected string) bool {
	return given != "" && expected != "" && subtle.ConstantTimeCompare([]byte(given), []byte(expected)) == 1
}

func (s *deviceStore) save(records []deviceRecord) error {
	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	if err := fileutil.WriteFileAtomic(s.path, data, 0o600); err != nil {
		return err
	}
	s.devices = records
	return nil
}

func (s *deviceStore) issue(name, platform string) (protocol.Device, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	d := protocol.Device{
		ID: "dev_" + rand.Text(), Name: name, Platform: platform,
		Principal: "owner", Scopes: []string{"*"}, CreatedAt: now, LastSeenAt: now,
	}
	token := rand.Text() + rand.Text()
	err := s.save(append(slices.Clone(s.devices), deviceRecord{Device: d, Hash: tokenHash(token)}))
	return d, token, err
}

func (s *deviceStore) authenticate(token string, scopes ...string) (protocol.Device, bool) {
	if token == "" {
		return protocol.Device{}, false
	}
	hash := tokenHash(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, d := range s.devices {
		if equalSecret(hash, d.Hash) && d.RevokedAt == nil && hasScope(d.Device, scopes...) {
			s.devices[i].LastSeenAt = time.Now().UTC()
			return s.devices[i].Device, true
		}
	}
	return protocol.Device{}, false
}

func (s *deviceStore) list() []protocol.Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	devices := make([]protocol.Device, 0, len(s.devices))
	for _, d := range s.devices {
		devices = append(devices, d.Device)
	}
	return devices
}

func (s *deviceStore) revoke(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, d := range s.devices {
		if d.ID == id && d.RevokedAt == nil {
			records := slices.Clone(s.devices)
			now := time.Now().UTC()
			records[i].RevokedAt = &now
			records[i].PushProvider, records[i].PushToken = "", ""
			if err := s.save(records); err != nil {
				return false, err
			}
			for _, closeConnection := range s.connections[id] {
				closeConnection()
			}
			delete(s.connections, id)
			return true, nil
		}
	}
	return false, nil
}

func (s *deviceStore) attach(id string, closeConnection func()) (func(), bool) {
	if !strings.HasPrefix(id, "dev_") {
		return func() {}, true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.devices {
		if d.ID != id || d.RevokedAt != nil {
			continue
		}
		s.next++
		n := s.next
		if s.connections[id] == nil {
			s.connections[id] = make(map[uint64]func())
		}
		s.connections[id][n] = closeConnection
		return func() {
			s.mu.Lock()
			delete(s.connections[id], n)
			if len(s.connections[id]) == 0 {
				delete(s.connections, id)
			}
			s.mu.Unlock()
		}, true
	}
	return nil, false
}

func remoteIP(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

type authPrincipal struct {
	Device      protocol.Device
	Subprotocol string
}

type authPrincipalKey struct{}

func principalFrom(r *http.Request) authPrincipal {
	principal, _ := r.Context().Value(authPrincipalKey{}).(authPrincipal)
	return principal
}

func hasScope(d protocol.Device, scopes ...string) bool {
	return slices.Contains(d.Scopes, "*") || slices.ContainsFunc(scopes, func(scope string) bool {
		return slices.Contains(d.Scopes, scope)
	})
}

// requestScopes lists alternatives, checked together during authentication.
func requestScopes(r *http.Request) []string {
	path := r.URL.Path
	switch {
	case path == "/v1/auth/devices" || (strings.HasPrefix(path, "/v1/auth/devices/") && r.Method == http.MethodDelete):
		return []string{"admin"}
	case strings.HasPrefix(path, "/v1/oauth/") || strings.HasSuffix(path, "/impact") || strings.HasPrefix(path, "/v1/config/operations/"):
		return []string{"admin"}
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		if path == protocol.AudioStatusRoute || path == "/v1/auth/me" || path == "/v1/info" {
			return []string{"read", "chat", "admin"}
		}
		return []string{"read", "admin"}
	case strings.HasPrefix(path, "/v1/approvals/"):
		return []string{"approve"}
	case path == protocol.TranscriptionRoute:
		return []string{"chat"}
	case strings.HasPrefix(path, "/v1/sessions/"):
		if r.Method == http.MethodDelete {
			return []string{"admin"}
		}
		return []string{"chat"}
	case strings.HasPrefix(path, "/v1/auth/devices/") && strings.HasSuffix(path, "/push-token"):
		return []string{"read"}
	default:
		return []string{"admin"}
	}
}

func ownerDevice(id string) protocol.Device {
	return protocol.Device{ID: id, Principal: "owner", Scopes: []string{"*"}}
}

func legacyPicoDevice() protocol.Device {
	return protocol.Device{ID: "legacy-pico", Principal: "pico", Scopes: []string{"chat", "read"}}
}

func (s *server) authorize(
	r *http.Request,
	legacy string,
	allowQuery bool,
	scopes ...string,
) (protocol.Device, string, bool) {
	if !s.requireAuth {
		return ownerDevice("anonymous"), "", true
	}
	check := func(token string) (protocol.Device, bool) {
		if d, ok := s.devices.authenticate(token, scopes...); ok {
			return d, true
		}
		if equalSecret(token, legacy) {
			d := legacyPicoDevice()
			if hasScope(d, scopes...) {
				return d, true
			}
			return protocol.Device{}, false
		}
		if net.ParseIP(remoteIP(r)).IsLoopback() && equalSecret(token, s.options.PIDToken) {
			return ownerDevice("local-pid"), true
		}
		return protocol.Device{}, false
	}
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		d, valid := check(token)
		return d, "", valid
	}
	for _, proto := range websocket.Subprotocols(r) {
		if token, ok := strings.CutPrefix(proto, "token."); ok {
			if d, valid := check(token); valid {
				return d, proto, true
			}
		}
	}
	if allowQuery && equalSecret(r.URL.Query().Get("token"), legacy) {
		d := legacyPicoDevice()
		if hasScope(d, scopes...) {
			return d, "", true
		}
	}
	return protocol.Device{}, "", false
}
