package store

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/fileutil"
)

type SavedGateway struct {
	ID       string                   `json:"id"`
	Name     string                   `json:"name"`
	Endpoint string                   `json:"endpoint"`
	Routes   []protocol.EndpointRoute `json:"routes,omitempty"`
}

func (g SavedGateway) AllRoutes() []protocol.EndpointRoute {
	routes := append([]protocol.EndpointRoute(nil), g.Routes...)
	if clean, err := protocol.NormalizeRouteURL(g.Endpoint); err == nil {
		hasEndpoint := false
		for _, r := range routes {
			if existing, err := protocol.NormalizeRouteURL(r.URL); err == nil && existing == clean {
				hasEndpoint = true
				break
			}
		}
		if !hasEndpoint {
			routes = append(routes, protocol.EndpointRoute{URL: clean})
		}
	}
	return protocol.NormalizeRoutes(routes)
}

var ErrSecretNotFound = mygo.ErrSecretNotFound

type SecretStore interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte) error
	Delete(key string) error
}

// MyGoSecrets falls back to process memory when the OS has no secret store.
type MyGoSecrets struct {
	mu      sync.Mutex
	session map[string][]byte
}

func (s *MyGoSecrets) Get(key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := mygo.Secrets.Get(key)
	if !errors.Is(err, errors.ErrUnsupported) {
		return data, err
	}
	if data, ok := s.session[key]; ok {
		return slices.Clone(data), nil
	}
	return nil, ErrSecretNotFound
}

func (s *MyGoSecrets) Set(key string, value []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := mygo.Secrets.Set(key, value)
	if errors.Is(err, errors.ErrUnsupported) {
		if s.session == nil {
			s.session = make(map[string][]byte)
		}
		s.session[key] = slices.Clone(value)
		return nil
	}
	if err == nil {
		delete(s.session, key)
	}
	return err
}

func (s *MyGoSecrets) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := mygo.Secrets.Delete(key)
	if err == nil || errors.Is(err, errors.ErrUnsupported) {
		delete(s.session, key)
		return nil
	}
	return err
}

type Registry struct {
	mu      sync.Mutex
	path    string
	secrets SecretStore
}

// NewRegistry takes the path to gateways.json.
func NewRegistry(path string, secrets SecretStore) *Registry {
	if secrets == nil {
		secrets = &MyGoSecrets{}
	}
	return &Registry{path: path, secrets: secrets}
}

func secretKey(id string) string { return "gateway/" + id }

func (r *Registry) List() ([]SavedGateway, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.load()
}

func (r *Registry) Token(id string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := r.secrets.Get(secretKey(id))
	return string(data), err
}

func (r *Registry) load() ([]SavedGateway, error) {
	if r.path == "" {
		return nil, errors.New("PicoBot data directory is unavailable")
	}
	data, err := os.ReadFile(r.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var items []SavedGateway
	if err := json.Unmarshal(data, &items); err != nil {
		// Preserve the corrupted file for diagnosis and fall back to an empty
		// registry so future Save/SaveMetadata/Remove calls recover writability.
		log.Printf("backing up corrupt gateways registry %s: %v", r.path, err)
		corruptPath := r.path + ".corrupt"
		_ = os.Remove(corruptPath)
		_ = os.Rename(r.path, corruptPath)
		return nil, nil
	}
	seen := make(map[string]bool, len(items))
	return slices.DeleteFunc(items, func(item SavedGateway) bool {
		if item.ID == "" || seen[item.ID] {
			return true
		}
		seen[item.ID] = true
		return false
	}), nil
}

func (r *Registry) Save(gateway SavedGateway, token string) error {
	if strings.TrimSpace(gateway.ID) == "" {
		return errors.New("Gateway ID is required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	items, err := r.load()
	if err != nil {
		return err
	}
	index := slices.IndexFunc(items, func(x SavedGateway) bool { return x.ID == gateway.ID })
	if index < 0 {
		items = append(items, gateway)
	} else {
		items[index] = gateway
	}
	return r.commit(items, gateway.ID, token)
}

// SaveMetadata persists only the gateway metadata in gateways.json without
// reading, modifying, or deleting credentials in the secret store.
func (r *Registry) SaveMetadata(gateway SavedGateway) error {
	if strings.TrimSpace(gateway.ID) == "" {
		return errors.New("Gateway ID is required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	items, err := r.load()
	if err != nil {
		return err
	}
	index := slices.IndexFunc(items, func(x SavedGateway) bool { return x.ID == gateway.ID })
	if index < 0 {
		items = append(items, gateway)
	} else {
		items[index] = gateway
	}
	return r.writeItems(items)
}

func (r *Registry) writeItems(items []SavedGateway) error {
	if items == nil {
		items = []SavedGateway{}
	}
	data, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return err
	}
	return fileutil.WriteFileAtomic(r.path, data, 0o600)
}

func (r *Registry) Remove(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	items, err := r.load()
	if err != nil {
		return err
	}
	items = slices.DeleteFunc(items, func(item SavedGateway) bool { return item.ID == id })
	return r.commit(items, id, "")
}

func (r *Registry) commit(items []SavedGateway, id, token string) error {
	if items == nil {
		items = []SavedGateway{}
	}
	data, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return err
	}
	key := secretKey(id)
	previous, getErr := r.secrets.Get(key)
	existed := getErr == nil
	if getErr != nil && !errors.Is(getErr, ErrSecretNotFound) && !errors.Is(getErr, os.ErrNotExist) {
		return getErr
	}
	change := func() error {
		if token != "" {
			return r.secrets.Set(key, []byte(token))
		}
		if existed {
			return r.secrets.Delete(key)
		}
		return nil
	}
	if err := change(); err != nil {
		return err
	}
	if err := fileutil.WriteFileAtomic(r.path, data, 0o600); err != nil {
		var rollback error
		switch {
		case existed:
			rollback = r.secrets.Set(key, previous)
		case token != "":
			rollback = r.secrets.Delete(key)
		}
		return errors.Join(err, rollback)
	}
	return nil
}
