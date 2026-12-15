package session

import "strings"

// ScopeVersionV1 is the first structured session-scope schema version.
const ScopeVersionV1 = 1

// SessionScope describes the semantic session partition selected for a turn.
type SessionScope struct {
	Version    int               `json:"version"`
	AgentID    string            `json:"agent_id"`
	Channel    string            `json:"channel"`
	Transport  string            `json:"transport,omitempty"` // Optional display metadata, excluded from the key.
	Account    string            `json:"account"`
	Dimensions []string          `json:"dimensions"`
	Values     map[string]string `json:"values"`
}

// SetTransport preserves the type of a named channel for offline history.
func (s *SessionScope) SetTransport(kind string) {
	s.Transport = ""
	if !strings.EqualFold(kind, s.Channel) {
		s.Transport = kind
	}
}

func (s *SessionScope) ChannelType() string {
	if s == nil {
		return ""
	}
	if s.Transport != "" {
		return s.Transport
	}
	return s.Channel
}

// ChatID returns the chat dimension without its chat-type prefix. The
// allocator stores it lowercased, so it matches case-insensitive chat IDs only.
func (s *SessionScope) ChatID() string {
	if s == nil {
		return ""
	}
	_, chatID, _ := strings.Cut(s.Values["chat"], ":")
	return chatID
}

// CloneScope returns a deep copy of scope.
func CloneScope(scope *SessionScope) *SessionScope {
	if scope == nil {
		return nil
	}
	cloned := *scope
	if len(scope.Dimensions) > 0 {
		cloned.Dimensions = append([]string(nil), scope.Dimensions...)
	}
	if len(scope.Values) > 0 {
		cloned.Values = make(map[string]string, len(scope.Values))
		for key, value := range scope.Values {
			cloned.Values[key] = value
		}
	}
	return &cloned
}
